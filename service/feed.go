package service

import (
	"context"
	"math/rand"
	"slices"
	"sort"
	"sync"

	"github.com/A-pen-app/feed-sdk/model"
	"github.com/A-pen-app/logging"
	"github.com/lib/pq"
)

func NewFeed[T model.Scorable](s store) *Service[T] {
	return &Service[T]{
		store: s,
	}
}

type Service[T model.Scorable] struct {
	store store
}

type store interface {
	GetPolicies(ctx context.Context) ([]model.Policy, error)
	GetColdstart(ctx context.Context) ([]model.Policy, error)
	GetColdstartByAudience(ctx context.Context, audience string) ([]model.Policy, error)
	GetColdstartBySpecialty(ctx context.Context, specialties []string) ([]model.Policy, error)
	PatchFeed(ctx context.Context, id string, feedtype model.FeedType, position int) error
	DeleteFeed(ctx context.Context, id string) error
	AddRelation(ctx context.Context, feedID, relatedFeedID string) error
	RemoveRelation(ctx context.Context, feedID, relatedFeedID string) error
	GetRelatedFeeds(ctx context.Context, feedID string) ([]string, error)
	CreateFeedPosition(ctx context.Context, feedID string, feedType model.FeedType, position int, policies pq.StringArray) error
	DeleteFeedPosition(ctx context.Context, feedID string, position int) error
}

func (f *Service[T]) GetFeeds(ctx context.Context, data []T) (model.Feeds[T], error) {
	coldstart, _ := ctx.Value(model.COLD_START_KEY).(bool)
	keepPositions, _ := ctx.Value(model.COLD_START_KEEP_POSITIONS_KEY).(bool)
	position, _ := ctx.Value(model.POSITION_KEY).(string)

	feeds := model.Feeds[T]{}
	for i := range data {
		feeds = append(
			feeds,
			model.Feed[T]{
				ID:   data[i].GetID(),
				Type: data[i].Feedtype(),
				Data: data[i],
			},
		)
	}

	// sort with scores
	feeds.Sort()

	if !coldstart {
		return f.placePositioned(ctx, feeds, nil)
	}

	logging.Infow(ctx, "coldstart feed retrieval", "position", position, "keep_positions", keepPositions)
	if !keepPositions {
		// Coldstart replaces every positioned feed.
		return f.insertColdstart(ctx, feeds)
	}
	// Coldstart alongside positioned feeds: coldstart feeds go into the first slots
	// of the unpositioned list, then positioned feeds take their absolute slots in
	// the final list, so coldstart never pushes a positioned feed down.
	return f.placePositioned(ctx, feeds, f.insertColdstart)
}

// insertColdstart moves at most 5 coldstart feeds to random slots among the first 10.
func (f *Service[T]) insertColdstart(ctx context.Context, feeds model.Feeds[T]) (model.Feeds[T], error) {
	// Prefer the caller-supplied coldstart id set (already merged across
	// audiences and filtered for watched feeds); fall back to the default
	// feed_coldstart table for callers that don't supply one.
	var idList []string
	if ids, ok := ctx.Value(model.COLD_START_IDS_KEY).([]string); ok && len(ids) > 0 {
		idList = slices.Clone(ids)
	} else {
		positions, err := f.store.GetColdstart(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range positions {
			idList = append(idList, p.FeedId)
		}
	}

	listed := make(map[string]bool, len(feeds))
	for _, feed := range feeds {
		listed[feed.ID] = true
	}
	idList = slices.DeleteFunc(idList, func(id string) bool { return !listed[id] })

	// Select at most 5 coldstart feed IDs
	if len(idList) > 5 {
		rand.Shuffle(len(idList), func(i, j int) {
			idList[i], idList[j] = idList[j], idList[i]
		})
		idList = idList[:5]
	}

	// Build set of coldstart feed IDs
	coldstartIDs := make(map[string]bool)
	for _, id := range idList {
		coldstartIDs[id] = true
	}

	// Remove coldstart feeds from list
	var coldstartFeeds []model.Feed[T]
	feeds = slices.DeleteFunc(feeds, func(feed model.Feed[T]) bool {
		if coldstartIDs[feed.ID] {
			coldstartFeeds = append(coldstartFeeds, feed)
			return true
		}
		return false
	})

	// Insert at random positions in first 10
	randomPositions := rand.Perm(10)[:len(coldstartFeeds)]
	sort.Ints(randomPositions)
	for i, pos := range randomPositions {
		if pos > len(feeds) {
			pos = len(feeds)
		}
		feeds = slices.Insert(feeds, pos, coldstartFeeds[i])
	}
	return feeds, nil
}

// placePositioned puts every feed that has a position in the feed table at that
// absolute slot, except those listed in UNPOSITIONED_IDS_KEY. Feeds in
// POSITION_OVERRIDES_KEY take their override slot instead. arrange, when set,
// reorders the unpositioned feeds before the positioned ones are placed.
func (f *Service[T]) placePositioned(ctx context.Context, feeds model.Feeds[T], arrange func(context.Context, model.Feeds[T]) (model.Feeds[T], error)) (model.Feeds[T], error) {
	positions, err := f.store.GetPolicies(ctx)
	if err != nil {
		return nil, err
	}

	// create a position map to speed up the discovery of positioned feeds.
	// Feeds the caller marked as unpositioned keep their scored slot.
	unpositioned, _ := ctx.Value(model.UNPOSITIONED_IDS_KEY).([]string)
	overrides := validOverrides(ctx, feeds)
	positionMap := make(map[string]int)
	for _, position := range positions {
		if slices.Contains(unpositioned, position.FeedId) {
			continue
		}
		if _, overridden := overrides[position.FeedId]; overridden {
			continue
		}
		positionMap[position.FeedId] = position.Position
	}

	if len(overrides) > 0 {
		return placeWithOverrides(ctx, feeds, positionMap, overrides, arrange)
	}

	// create a position->feed map
	positionedFeedMap := make(map[int]model.Feed[T])

	nonPositionedFeeds := feeds[:0]
	for i := 0; i < len(feeds); i++ {
		if v, exists := positionMap[feeds[i].ID]; exists {
			// if the feed is positioned, put it into map
			positionedFeedMap[v] = feeds[i]
		} else {
			// collect it otherwise
			nonPositionedFeeds = append(nonPositionedFeeds, feeds[i])
		}
	}
	feeds = nonPositionedFeeds

	if arrange != nil {
		if feeds, err = arrange(ctx, feeds); err != nil {
			return nil, err
		}
	}

	for _, p := range positions {
		if feed, exist := positionedFeedMap[p.Position]; exist {
			if len(feeds) < p.Position {
				feeds = append(feeds, feed)
			} else {
				feeds = slices.Insert(feeds, p.Position, feed)
			}
		}
	}

	return feeds, nil
}

func validOverrides[T model.Scorable](ctx context.Context, feeds model.Feeds[T]) map[string]int {
	raw, _ := ctx.Value(model.POSITION_OVERRIDES_KEY).(map[string]int)
	if len(raw) == 0 {
		return nil
	}
	valid := make(map[string]int, len(raw))
	for _, feed := range feeds {
		if pos, ok := raw[feed.ID]; ok && pos >= 0 {
			valid[feed.ID] = pos
		}
	}
	return valid
}

type placement[T model.Scorable] struct {
	feed     model.Feed[T]
	position int
	override bool
	rank     int
}

func placeWithOverrides[T model.Scorable](ctx context.Context, feeds model.Feeds[T], positionMap, overrides map[string]int, arrange func(context.Context, model.Feeds[T]) (model.Feeds[T], error)) (model.Feeds[T], error) {
	var placements []placement[T]
	rest := make(model.Feeds[T], 0, len(feeds))
	for i, feed := range feeds {
		if pos, ok := overrides[feed.ID]; ok {
			placements = append(placements, placement[T]{feed: feed, position: pos, override: true, rank: i})
		} else if pos, ok := positionMap[feed.ID]; ok {
			placements = append(placements, placement[T]{feed: feed, position: pos, rank: i})
		} else {
			rest = append(rest, feed)
		}
	}

	if arrange != nil {
		var err error
		if rest, err = arrange(ctx, rest); err != nil {
			return nil, err
		}
	}

	sort.Slice(placements, func(i, j int) bool {
		a, b := placements[i], placements[j]
		if a.position != b.position {
			return a.position < b.position
		}
		if a.override != b.override {
			return a.override
		}
		return a.rank < b.rank
	})

	last := -1
	for _, p := range placements {
		at := max(p.position, last+1)
		if at > len(rest) {
			at = len(rest)
		}
		rest = slices.Insert(rest, at, p.feed)
		last = at
	}
	return rest, nil
}

func (f *Service[T]) GetPolicies(ctx context.Context, maxPositions int) ([]model.Policy, error) {
	usedPositions, err := f.store.GetPolicies(ctx)
	if err != nil {
		return nil, err
	}
	positions := []model.Policy{}
	for i, j := 0, 0; i < maxPositions; i++ {
		if j < len(usedPositions) {
			if usedPositions[j].Position == i {
				positions = append(positions, usedPositions[j])
				j++
				continue
			}
		}
		positions = append(positions, model.Policy{
			Position: i,
		})
	}
	return positions, nil
}

// GetColdstartBySpecialty returns the specialty coldstart policies matching the
// given specialties (see store.GetColdstartBySpecialty).
func (f *Service[T]) GetColdstartBySpecialty(ctx context.Context, specialties []string) ([]model.Policy, error) {
	return f.store.GetColdstartBySpecialty(ctx, specialties)
}

func (f *Service[T]) GetColdstartPolicies(ctx context.Context) ([]model.Policy, error) {
	return f.store.GetColdstart(ctx)
}

// GetColdstartByAudience returns the coldstart policies for a single audience
// (see model.ColdstartAudience*). Callers that match several audiences merge the
// results themselves.
func (f *Service[T]) GetColdstartByAudience(ctx context.Context, audience string) ([]model.Policy, error) {
	return f.store.GetColdstartByAudience(ctx, audience)
}

func (s *Service[T]) PatchFeed(ctx context.Context, id string, feedtype model.FeedType, position int) error {
	return s.store.PatchFeed(ctx, id, feedtype, position)
}

func (s *Service[T]) DeleteFeed(ctx context.Context, id string) error {
	return s.store.DeleteFeed(ctx, id)
}

func (s *Service[T]) CreateFeedPosition(ctx context.Context, feedID string, feedType model.FeedType, position int, policies pq.StringArray) error {
	return s.store.CreateFeedPosition(ctx, feedID, feedType, position, policies)
}

func (s *Service[T]) DeleteFeedPosition(ctx context.Context, feedID string, position int) error {
	return s.store.DeleteFeedPosition(ctx, feedID, position)
}

func (f *Service[T]) BuildPolicyViolationMap(ctx context.Context, userID string, policyMap map[string]*model.Policy, resolver model.PolicyResolver, opts ...model.PolicyOption) map[string]string {
	var (
		violation = make(map[string]string)
		mu        sync.Mutex
		wg        sync.WaitGroup
	)

	o := model.ApplyPolicyOptions(opts...)
	failClosed := func(postID string, policies []string, reason string) {
		if !o.FailClosed || len(policies) == 0 {
			return
		}
		logging.Errorw(ctx, "feed policy check aborted, hiding feed (fail-closed)", "alert_key", model.PolicyResolverAlertKey, "feed_id", postID, "reason", reason)
		mu.Lock()
		violation[postID] = policies[0]
		mu.Unlock()
	}

	for postID, policy := range policyMap {
		wg.Add(1)
		go func(postID string, policies []string) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					logging.Errorw(ctx, "panic recovered in policy violation check", "post_id", postID, "error", r)
					failClosed(postID, policies, "panic")
				}
			}()
			for _, pol := range policies {
				select {
				case <-ctx.Done():
					failClosed(postID, policies, "context done")
					return
				default:
				}
				if model.PolicyType(pol).Violated(ctx, userID, postID, resolver, opts...) {
					mu.Lock()
					violation[postID] = pol
					mu.Unlock()
					return
				}
			}
		}(postID, policy.Policies)
	}

	wg.Wait()
	return violation
}

func (s *Service[T]) GetRelatedFeeds(ctx context.Context, feedID string) ([]string, error) {
	return s.store.GetRelatedFeeds(ctx, feedID)
}
