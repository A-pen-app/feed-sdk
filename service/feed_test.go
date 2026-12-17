package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/A-pen-app/feed-sdk/model"
	"github.com/A-pen-app/logging"
	"github.com/lib/pq"
)

func TestMain(m *testing.M) {
	// Initialize logging for tests to prevent nil pointer panics
	_ = logging.Initialize(&logging.Config{
		ProjectID:   "test",
		Development: true,
	})
	defer logging.Finalize()
	os.Exit(m.Run())
}

// Mock implementation of Scorable for testing
type MockPost struct {
	id       string
	feedType model.FeedType
	score    float64
}

func (m MockPost) GetID() string {
	return m.id
}

func (m MockPost) Feedtype() model.FeedType {
	return m.feedType
}

func (m MockPost) Score() float64 {
	return m.score
}

// Mock store implementation
type mockStore struct {
	policies      []model.Policy
	policiesErr   error
	patchErr      error
	deleteErr     error
	relatedFeeds  map[string][]string
	addErr        error
	removeErr     error
	getRelatedErr error
	policiesCalls int
}

func (m *mockStore) GetPolicies(ctx context.Context) ([]model.Policy, error) {
	m.policiesCalls++
	if m.policiesErr != nil {
		return nil, m.policiesErr
	}
	return m.policies, nil
}

func (m *mockStore) GetColdstart(ctx context.Context) ([]model.Policy, error) {
	if m.policiesErr != nil {
		return nil, m.policiesErr
	}
	return m.policies, nil
}

func (m *mockStore) GetColdstartByAudience(ctx context.Context, audience string) ([]model.Policy, error) {
	if m.policiesErr != nil {
		return nil, m.policiesErr
	}
	return m.policies, nil
}

func (m *mockStore) GetColdstartBySpecialty(ctx context.Context, specialties []string) ([]model.Policy, error) {
	if m.policiesErr != nil {
		return nil, m.policiesErr
	}
	return m.policies, nil
}

func (m *mockStore) PatchFeed(ctx context.Context, id string, feedtype model.FeedType, position int) error {
	return m.patchErr
}

func (m *mockStore) DeleteFeed(ctx context.Context, id string) error {
	return m.deleteErr
}

func (m *mockStore) AddRelation(ctx context.Context, feedID, relatedFeedID string) error {
	return m.addErr
}

func (m *mockStore) RemoveRelation(ctx context.Context, feedID, relatedFeedID string) error {
	return m.removeErr
}

func (m *mockStore) GetRelatedFeeds(ctx context.Context, feedID string) ([]string, error) {
	if m.getRelatedErr != nil {
		return nil, m.getRelatedErr
	}
	if m.relatedFeeds == nil {
		return []string{}, nil
	}
	if feeds, exists := m.relatedFeeds[feedID]; exists {
		return feeds, nil
	}
	return []string{}, nil
}

func (m *mockStore) CreateFeedPosition(ctx context.Context, feedID string, feedType model.FeedType, position int, policies pq.StringArray) error {
	return nil
}

func (m *mockStore) DeleteFeedPosition(ctx context.Context, feedID string, position int) error {
	return nil
}

// Mock policy resolver
type mockPolicyResolver struct {
	viewCounts       map[string]int64
	uniqueViewCounts map[string]int64
	userAttrs        map[string][]string
	err              error
	userAttrsErr     error
}

func (m *mockPolicyResolver) GetPostViewCount(ctx context.Context, postID string, uniqueUser bool, interval int64) (int64, error) {
	if m.err != nil {
		return 0, m.err
	}
	if uniqueUser {
		if count, exists := m.uniqueViewCounts[postID]; exists {
			return count, nil
		}
	} else {
		if count, exists := m.viewCounts[postID]; exists {
			return count, nil
		}
	}
	return 0, nil
}

func (m *mockPolicyResolver) GetViewerPostViewCount(ctx context.Context, postID, userID string) (int64, error) {
	if m.err != nil {
		return 0, m.err
	}
	// For testing purposes, return 0 by default
	return 0, nil
}

func (m *mockPolicyResolver) GetPostUniqueUserViewCount(ctx context.Context, postID string) (int64, error) {
	if m.err != nil {
		return 0, m.err
	}
	if count, exists := m.uniqueViewCounts[postID]; exists {
		return count, nil
	}
	return 0, nil
}

func (m *mockPolicyResolver) GetUserAttribute(ctx context.Context, userID string) ([]string, error) {
	if m.userAttrsErr != nil {
		return nil, m.userAttrsErr
	}
	if attrs, exists := m.userAttrs[userID]; exists {
		return attrs, nil
	}
	return []string{}, nil
}

func TestGetFeeds(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name          string
		input         []MockPost
		policies      []model.Policy
		storeErr      error
		expectedIDs   []string // Expected order after sorting and positioning
		expectedError bool
	}{
		{
			name: "basic sorting without policies",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
				{id: "post2", feedType: model.TypePost, score: 100.0},
				{id: "post3", feedType: model.TypePost, score: 75.0},
			},
			policies:    []model.Policy{},
			expectedIDs: []string{"post2", "post3", "post1"},
		},
		{
			name: "positioning at index 0",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
				{id: "post2", feedType: model.TypePost, score: 100.0},
				{id: "post3", feedType: model.TypePost, score: 75.0},
			},
			policies: []model.Policy{
				{FeedId: "post1", Position: 0},
			},
			expectedIDs: []string{"post1", "post2", "post3"},
		},
		{
			name: "positioning in middle",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
				{id: "post2", feedType: model.TypePost, score: 100.0},
				{id: "post3", feedType: model.TypePost, score: 75.0},
			},
			policies: []model.Policy{
				{FeedId: "post1", Position: 1},
			},
			expectedIDs: []string{"post2", "post1", "post3"},
		},
		{
			name: "positioning at end",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
				{id: "post2", feedType: model.TypePost, score: 100.0},
				{id: "post3", feedType: model.TypePost, score: 75.0},
			},
			policies: []model.Policy{
				{FeedId: "post2", Position: 2},
			},
			expectedIDs: []string{"post3", "post1", "post2"},
		},
		{
			name: "multiple positioned feeds",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
				{id: "post2", feedType: model.TypePost, score: 100.0},
				{id: "post3", feedType: model.TypePost, score: 75.0},
				{id: "post4", feedType: model.TypePost, score: 60.0},
			},
			policies: []model.Policy{
				{FeedId: "post1", Position: 0},
				{FeedId: "post4", Position: 2},
			},
			expectedIDs: []string{"post1", "post2", "post4", "post3"},
		},
		{
			name: "store returns error",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
			},
			storeErr:      errors.New("database error"),
			expectedError: true,
		},
		{
			name:        "empty input",
			input:       []MockPost{},
			policies:    []model.Policy{},
			expectedIDs: []string{},
		},
		// TypePosts specific tests
		{
			name: "TypePosts basic sorting without policies",
			input: []MockPost{
				{id: "posts1", feedType: model.TypePosts, score: 40.0},
				{id: "posts2", feedType: model.TypePosts, score: 90.0},
				{id: "posts3", feedType: model.TypePosts, score: 65.0},
			},
			policies:    []model.Policy{},
			expectedIDs: []string{"posts2", "posts3", "posts1"},
		},
		{
			name: "TypePosts positioning at index 0",
			input: []MockPost{
				{id: "posts1", feedType: model.TypePosts, score: 40.0},
				{id: "posts2", feedType: model.TypePosts, score: 90.0},
				{id: "posts3", feedType: model.TypePosts, score: 65.0},
			},
			policies: []model.Policy{
				{FeedId: "posts1", FeedType: model.TypePosts, Position: 0},
			},
			expectedIDs: []string{"posts1", "posts2", "posts3"},
		},
		{
			name: "TypePosts positioning in middle",
			input: []MockPost{
				{id: "posts1", feedType: model.TypePosts, score: 40.0},
				{id: "posts2", feedType: model.TypePosts, score: 90.0},
				{id: "posts3", feedType: model.TypePosts, score: 65.0},
			},
			policies: []model.Policy{
				{FeedId: "posts1", FeedType: model.TypePosts, Position: 1},
			},
			expectedIDs: []string{"posts2", "posts1", "posts3"},
		},
		{
			name: "TypePosts multiple positioned feeds",
			input: []MockPost{
				{id: "posts1", feedType: model.TypePosts, score: 40.0},
				{id: "posts2", feedType: model.TypePosts, score: 90.0},
				{id: "posts3", feedType: model.TypePosts, score: 65.0},
				{id: "posts4", feedType: model.TypePosts, score: 55.0},
			},
			policies: []model.Policy{
				{FeedId: "posts1", FeedType: model.TypePosts, Position: 0},
				{FeedId: "posts4", FeedType: model.TypePosts, Position: 2},
			},
			expectedIDs: []string{"posts1", "posts2", "posts4", "posts3"},
		},
		{
			name: "mixed TypePost and TypePosts sorting",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
				{id: "posts1", feedType: model.TypePosts, score: 80.0},
				{id: "post2", feedType: model.TypePost, score: 70.0},
				{id: "posts2", feedType: model.TypePosts, score: 60.0},
			},
			policies:    []model.Policy{},
			expectedIDs: []string{"posts1", "post2", "posts2", "post1"},
		},
		{
			name: "mixed types with positioning",
			input: []MockPost{
				{id: "post1", feedType: model.TypePost, score: 50.0},
				{id: "posts1", feedType: model.TypePosts, score: 80.0},
				{id: "banner1", feedType: model.TypeBanners, score: 70.0},
				{id: "chat1", feedType: model.TypeChat, score: 60.0},
			},
			policies: []model.Policy{
				{FeedId: "chat1", FeedType: model.TypeChat, Position: 0},
			},
			expectedIDs: []string{"chat1", "posts1", "banner1", "post1"},
		},
		{
			name: "TypePosts single feed",
			input: []MockPost{
				{id: "posts1", feedType: model.TypePosts, score: 100.0},
			},
			policies:    []model.Policy{},
			expectedIDs: []string{"posts1"},
		},
		{
			name: "TypePosts with equal scores",
			input: []MockPost{
				{id: "posts1", feedType: model.TypePosts, score: 50.0},
				{id: "posts2", feedType: model.TypePosts, score: 50.0},
				{id: "posts3", feedType: model.TypePosts, score: 50.0},
			},
			policies:    []model.Policy{},
			expectedIDs: []string{"posts1", "posts2", "posts3"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockStore := &mockStore{
				policies:    tt.policies,
				policiesErr: tt.storeErr,
			}
			svc := NewFeed[MockPost](mockStore)

			feeds, err := svc.GetFeeds(ctx, tt.input)

			if tt.expectedError {
				if err == nil {
					t.Fatal("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(feeds) != len(tt.expectedIDs) {
				t.Fatalf("expected %d feeds, got %d", len(tt.expectedIDs), len(feeds))
			}

			for i, expectedID := range tt.expectedIDs {
				if feeds[i].ID != expectedID {
					t.Errorf("at position %d: expected ID %s, got %s", i, expectedID, feeds[i].ID)
				}
			}
		})
	}
}

func TestGetPolicies(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name           string
		maxPositions   int
		usedPolicies   []model.Policy
		storeErr       error
		expectedCount  int
		expectedError  bool
		validateResult func(t *testing.T, policies []model.Policy)
	}{
		{
			name:          "generate policies with no used positions",
			maxPositions:  5,
			usedPolicies:  []model.Policy{},
			expectedCount: 5,
			validateResult: func(t *testing.T, policies []model.Policy) {
				for i := 0; i < 5; i++ {
					if policies[i].Position != i {
						t.Errorf("at index %d: expected position %d, got %d", i, i, policies[i].Position)
					}
					if policies[i].FeedId != "" {
						t.Errorf("at index %d: expected empty FeedId, got %s", i, policies[i].FeedId)
					}
				}
			},
		},
		{
			name:         "mix used and empty positions",
			maxPositions: 5,
			usedPolicies: []model.Policy{
				{FeedId: "feed1", FeedType: model.TypePost, Position: 1},
				{FeedId: "feed2", FeedType: model.TypePost, Position: 3},
			},
			expectedCount: 5,
			validateResult: func(t *testing.T, policies []model.Policy) {
				// Position 0: empty
				if policies[0].FeedId != "" || policies[0].Position != 0 {
					t.Errorf("position 0: expected empty policy")
				}
				// Position 1: feed1
				if policies[1].FeedId != "feed1" || policies[1].Position != 1 {
					t.Errorf("position 1: expected feed1")
				}
				// Position 2: empty
				if policies[2].FeedId != "" || policies[2].Position != 2 {
					t.Errorf("position 2: expected empty policy")
				}
				// Position 3: feed2
				if policies[3].FeedId != "feed2" || policies[3].Position != 3 {
					t.Errorf("position 3: expected feed2")
				}
				// Position 4: empty
				if policies[4].FeedId != "" || policies[4].Position != 4 {
					t.Errorf("position 4: expected empty policy")
				}
			},
		},
		{
			name:         "consecutive used positions",
			maxPositions: 3,
			usedPolicies: []model.Policy{
				{FeedId: "feed1", FeedType: model.TypePost, Position: 0},
				{FeedId: "feed2", FeedType: model.TypePost, Position: 1},
				{FeedId: "feed3", FeedType: model.TypePost, Position: 2},
			},
			expectedCount: 3,
			validateResult: func(t *testing.T, policies []model.Policy) {
				for i := 0; i < 3; i++ {
					expectedID := fmt.Sprintf("feed%d", i+1)
					if policies[i].FeedId != expectedID {
						t.Errorf("at position %d: expected %s, got %s", i, expectedID, policies[i].FeedId)
					}
				}
			},
		},
		{
			name:          "store returns error",
			maxPositions:  3,
			storeErr:      errors.New("database error"),
			expectedError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockStore := &mockStore{
				policies:    tt.usedPolicies,
				policiesErr: tt.storeErr,
			}
			svc := NewFeed[MockPost](mockStore)

			policies, err := svc.GetPolicies(ctx, tt.maxPositions)

			if tt.expectedError {
				if err == nil {
					t.Fatal("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(policies) != tt.expectedCount {
				t.Fatalf("expected %d policies, got %d", tt.expectedCount, len(policies))
			}

			if tt.validateResult != nil {
				tt.validateResult(t, policies)
			}
		})
	}
}

func TestPatchFeed(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name          string
		id            string
		feedType      model.FeedType
		position      int
		storeErr      error
		expectedError bool
	}{
		{
			name:     "successful patch",
			id:       "feed123",
			feedType: model.TypePost,
			position: 5,
		},
		{
			name:          "store returns error",
			id:            "feed123",
			feedType:      model.TypePost,
			position:      5,
			storeErr:      errors.New("database error"),
			expectedError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockStore := &mockStore{
				patchErr: tt.storeErr,
			}
			svc := NewFeed[MockPost](mockStore)

			err := svc.PatchFeed(ctx, tt.id, tt.feedType, tt.position)

			if tt.expectedError {
				if err == nil {
					t.Fatal("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDeleteFeed(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name          string
		id            string
		storeErr      error
		expectedError bool
	}{
		{
			name: "successful delete",
			id:   "feed123",
		},
		{
			name:          "store returns error",
			id:            "feed123",
			storeErr:      errors.New("database error"),
			expectedError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockStore := &mockStore{
				deleteErr: tt.storeErr,
			}
			svc := NewFeed[MockPost](mockStore)

			err := svc.DeleteFeed(ctx, tt.id)

			if tt.expectedError {
				if err == nil {
					t.Fatal("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestBuildPolicyViolationMap(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name               string
		policyMap          map[string]*model.Policy
		resolver           model.PolicyResolver
		expectedViolations map[string]string
	}{
		{
			name:               "empty policy map",
			policyMap:          map[string]*model.Policy{},
			resolver:           &mockPolicyResolver{},
			expectedViolations: map[string]string{},
		},
		{
			name: "exposure policy - no violation",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"exposure:1000"},
				},
			},
			resolver: &mockPolicyResolver{
				viewCounts: map[string]int64{"post1": 500},
			},
			expectedViolations: map[string]string{},
		},
		{
			name: "exposure policy - violation",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"exposure:1000"},
				},
			},
			resolver: &mockPolicyResolver{
				viewCounts: map[string]int64{"post1": 1500},
			},
			expectedViolations: map[string]string{
				"post1": "exposure:1000",
			},
		},
		{
			name: "inexpose policy - not yet exposed (violation)",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"inexpose:9999999999"}, // Far future timestamp
				},
			},
			resolver: &mockPolicyResolver{},
			expectedViolations: map[string]string{
				"post1": "inexpose:9999999999",
			},
		},
		{
			name: "inexpose policy - can be exposed (no violation)",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"inexpose:1000000000"}, // Old timestamp
				},
			},
			resolver:           &mockPolicyResolver{},
			expectedViolations: map[string]string{},
		},
		{
			name: "unexpose policy - already expired (violation)",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"unexpose:1000000000"}, // Old timestamp
				},
			},
			resolver: &mockPolicyResolver{},
			expectedViolations: map[string]string{
				"post1": "unexpose:1000000000",
			},
		},
		{
			name: "unexpose policy - not expired (no violation)",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"unexpose:9999999999"}, // Far future
				},
			},
			resolver:           &mockPolicyResolver{},
			expectedViolations: map[string]string{},
		},
		{
			name: "multiple policies with first violation",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId: "post1",
					Policies: pq.StringArray{
						"exposure:1000",
						"unexpose:9999999999",
					},
				},
			},
			resolver: &mockPolicyResolver{
				viewCounts: map[string]int64{"post1": 1500},
			},
			expectedViolations: map[string]string{
				"post1": "exposure:1000", // First violation stops checking
			},
		},
		{
			name: "multiple feeds with mixed violations",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"exposure:1000"},
				},
				"post2": {
					FeedId:   "post2",
					Policies: pq.StringArray{"exposure:1000"},
				},
				"post3": {
					FeedId:   "post3",
					Policies: pq.StringArray{"inexpose:1000000000"},
				},
			},
			resolver: &mockPolicyResolver{
				viewCounts: map[string]int64{
					"post1": 500,  // No violation
					"post2": 1500, // Violation
				},
			},
			expectedViolations: map[string]string{
				"post2": "exposure:1000",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockStore := &mockStore{}
			svc := NewFeed[MockPost](mockStore)

			violations := svc.BuildPolicyViolationMap(ctx, "test-user", tt.policyMap, tt.resolver)

			if len(violations) != len(tt.expectedViolations) {
				t.Fatalf("expected %d violations, got %d", len(tt.expectedViolations), len(violations))
			}

			for feedID, expectedPolicy := range tt.expectedViolations {
				if actualPolicy, exists := violations[feedID]; !exists {
					t.Errorf("expected violation for feed %s, but not found", feedID)
				} else if actualPolicy != expectedPolicy {
					t.Errorf("for feed %s: expected policy %s, got %s", feedID, expectedPolicy, actualPolicy)
				}
			}

			// Check for unexpected violations
			for feedID := range violations {
				if _, expected := tt.expectedViolations[feedID]; !expected {
					t.Errorf("unexpected violation for feed %s", feedID)
				}
			}
		})
	}
}

func TestCheckPolicyViolation(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Unix()

	tests := []struct {
		name               string
		feedID             string
		policies           []string
		resolver           model.PolicyResolver
		expectedViolation  bool
		expectedPolicyName string
	}{
		{
			name:              "invalid policy format - no colon",
			feedID:            "post1",
			policies:          []string{"invalid"},
			resolver:          &mockPolicyResolver{},
			expectedViolation: false,
		},
		{
			name:              "invalid policy setting - not a number",
			feedID:            "post1",
			policies:          []string{"exposure:abc"},
			resolver:          &mockPolicyResolver{},
			expectedViolation: false,
		},
		{
			name:              "unknown policy type",
			feedID:            "post1",
			policies:          []string{"unknown:1000"},
			resolver:          &mockPolicyResolver{},
			expectedViolation: false,
		},
		{
			name:              "exposure with nil resolver",
			feedID:            "post1",
			policies:          []string{"exposure:1000"},
			resolver:          nil,
			expectedViolation: false,
		},
		{
			name:     "exposure with resolver error",
			feedID:   "post1",
			policies: []string{"exposure:1000"},
			resolver: &mockPolicyResolver{
				err: errors.New("resolver error"),
			},
			expectedViolation: false,
		},
		{
			name:               "inexpose - current time before threshold",
			feedID:             "post1",
			policies:           []string{"inexpose:" + strconv.FormatInt(now+10000, 10)},
			resolver:           &mockPolicyResolver{},
			expectedViolation:  true,
			expectedPolicyName: "inexpose:" + strconv.FormatInt(now+10000, 10),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockStore := &mockStore{}
			svc := NewFeed[MockPost](mockStore)

			policyMap := map[string]*model.Policy{
				tt.feedID: {Policies: tt.policies},
			}
			violation := svc.BuildPolicyViolationMap(ctx, "test-user", policyMap, tt.resolver)

			if tt.expectedViolation {
				if _, exists := violation[tt.feedID]; !exists {
					t.Errorf("expected violation for feed %s, but not found", tt.feedID)
				} else if violation[tt.feedID] != tt.expectedPolicyName {
					t.Errorf("expected policy %s, got %s", tt.expectedPolicyName, violation[tt.feedID])
				}
			} else {
				if _, exists := violation[tt.feedID]; exists {
					t.Errorf("unexpected violation for feed %s: %s", tt.feedID, violation[tt.feedID])
				}
			}
		})
	}
}

func TestBuildPolicyViolationMap_IstargetPolicy(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name               string
		userID             string
		policyMap          map[string]*model.Policy
		userAttrs          map[string][]string
		expectedViolations map[string]string
		description        string
	}{
		{
			name:   "user has matching target attribute",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium", "verified"},
			},
			expectedViolations: map[string]string{},
			description:        "Post should be visible when user has the target attribute",
		},
		{
			name:   "user does not have matching target attribute",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"basic", "verified"},
			},
			expectedViolations: map[string]string{
				"post1": "istarget:premium",
			},
			description: "Post should be hidden when user lacks the target attribute",
		},
		{
			name:   "user has empty attributes list",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {},
			},
			expectedViolations: map[string]string{
				"post1": "istarget:premium",
			},
			description: "Post should be hidden when user has no attributes",
		},
		{
			name:   "multiple posts with different target attributes",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
				"post2": {
					FeedId:   "post2",
					Policies: pq.StringArray{"istarget:verified"},
				},
				"post3": {
					FeedId:   "post3",
					Policies: pq.StringArray{"istarget:admin"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium", "verified"},
			},
			expectedViolations: map[string]string{
				"post3": "istarget:admin",
			},
			description: "Only posts requiring missing attributes should be hidden",
		},
		{
			name:   "case insensitive attribute matching",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:Premium"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium"},
			},
			expectedViolations: map[string]string{},
			description:        "Attribute matching should be case-insensitive",
		},
		{
			name:   "lower-case policy matches upper-case resolver attribute",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:cardiology"},
				},
				"post2": {
					FeedId:   "post2",
					Policies: pq.StringArray{"istarget:internal_medicine"},
				},
				"post3": {
					FeedId:   "post3",
					Policies: pq.StringArray{"istarget:male"},
				},
			},
			userAttrs: map[string][]string{
				// Verbatim shape of what apen-api's GetUserAttribute returns:
				// specialty keys and gender are upper-cased at the source.
				"user1": {"Male", "doctor", "Cardiology", "Internal_medicine"},
			},
			expectedViolations: map[string]string{},
			description:        "validate_policies_format forces lower-case params, so upper-case attributes must still match",
		},
		{
			name:   "user with many attributes matches one target",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:verified"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"basic", "active", "verified", "subscribed", "member"},
			},
			expectedViolations: map[string]string{},
			description:        "Post should be visible when target is found among many attributes",
		},
		{
			name:   "exact string match required",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:prem"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium"},
			},
			expectedViolations: map[string]string{
				"post1": "istarget:prem",
			},
			description: "Partial matches should not count - exact match required",
		},
		{
			name:   "attribute with underscore",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:vip_2024"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"vip_2024", "active"},
			},
			expectedViolations: map[string]string{},
			description:        "Target attributes with underscores should work",
		},
		{
			name:   "attribute with dash in value",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:vip-2024"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"vip-2024", "active"},
			},
			expectedViolations: map[string]string{},
			description:        "With colon separator, dashes in attribute value work correctly",
		},
		{
			name:   "user not in attributes map",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
			},
			userAttrs: map[string][]string{
				"user2": {"premium"},
			},
			expectedViolations: map[string]string{
				"post1": "istarget:premium",
			},
			description: "Post should be hidden when user not found in attributes map",
		},
		{
			name:   "multiple istarget policies - all must match",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium", "istarget:verified"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium"},
			},
			expectedViolations: map[string]string{
				"post1": "istarget:verified",
			},
			description: "First violation should be returned when multiple istarget policies exist",
		},
		{
			name:   "multi-value istarget - matches any alternative",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:cardiology:neurology:dermatology"},
				},
				"post2": {
					FeedId:   "post2",
					Policies: pq.StringArray{"istarget:neurology:cardiology"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"Cardiology"},
			},
			expectedViolations: map[string]string{},
			description:        "One matching alternative is enough, wherever it sits in the list",
		},
		{
			name:   "multi-value istarget - no alternative matches",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:cardiology:neurology"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"Dermatology"},
			},
			expectedViolations: map[string]string{
				"post1": "istarget:cardiology:neurology",
			},
			description: "Violated only when the user holds none of the alternatives",
		},
		{
			name:   "multi-value ORs within a policy, ANDs across policies",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:cardiology:neurology", "istarget:male"},
				},
				"post2": {
					FeedId:   "post2",
					Policies: pq.StringArray{"istarget:cardiology:neurology", "istarget:female"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"Male", "Cardiology"},
			},
			expectedViolations: map[string]string{
				"post2": "istarget:female",
			},
			description: "(cardiology OR neurology) AND male — the audience-filter shape",
		},
		{
			name:   "istarget with other policies - istarget checked in order",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"exposure:1000", "istarget:premium"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"basic"},
			},
			expectedViolations: map[string]string{
				"post1": "istarget:premium",
			},
			description: "Istarget policy should be evaluated after exposure if exposure passes",
		},
		{
			name:   "empty target attribute parameter",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium", ""},
			},
			expectedViolations: map[string]string{},
			description:        "Empty string target should match empty string in user attributes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver := &mockPolicyResolver{
				userAttrs:    tt.userAttrs,
				viewCounts:   map[string]int64{},
				userAttrsErr: nil,
			}

			service := NewFeed[MockPost](&mockStore{})
			violations := service.BuildPolicyViolationMap(ctx, tt.userID, tt.policyMap, resolver)

			if len(violations) != len(tt.expectedViolations) {
				t.Errorf("%s: expected %d violations, got %d\nExpected: %v\nGot: %v",
					tt.description, len(tt.expectedViolations), len(violations),
					tt.expectedViolations, violations)
			}

			for postID, expectedPolicy := range tt.expectedViolations {
				if actualPolicy, exists := violations[postID]; !exists {
					t.Errorf("%s: expected violation for post %s with policy %s, but not found",
						tt.description, postID, expectedPolicy)
				} else if actualPolicy != expectedPolicy {
					t.Errorf("%s: expected policy %s for post %s, got %s",
						tt.description, expectedPolicy, postID, actualPolicy)
				}
			}

			for postID := range violations {
				if _, expected := tt.expectedViolations[postID]; !expected {
					t.Errorf("%s: unexpected violation for post %s: %s",
						tt.description, postID, violations[postID])
				}
			}
		})
	}
}

func TestBuildPolicyViolationMap_IstargetErrorHandling(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name               string
		userID             string
		policyMap          map[string]*model.Policy
		resolver           model.PolicyResolver
		expectedViolations map[string]string
		description        string
	}{
		{
			name:   "resolver returns error for user attributes",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
			},
			resolver: &mockPolicyResolver{
				userAttrs:    map[string][]string{},
				userAttrsErr: errors.New("database error"),
			},
			expectedViolations: map[string]string{},
			description:        "Post should not be hidden when resolver returns error",
		},
		{
			name:   "multiple feeds with resolver error",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
				"post2": {
					FeedId:   "post2",
					Policies: pq.StringArray{"istarget:verified"},
				},
			},
			resolver: &mockPolicyResolver{
				userAttrs:    map[string][]string{},
				userAttrsErr: errors.New("service unavailable"),
			},
			expectedViolations: map[string]string{},
			description:        "All istarget policies should be skipped when resolver errors",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewFeed[MockPost](&mockStore{})
			violations := service.BuildPolicyViolationMap(ctx, tt.userID, tt.policyMap, tt.resolver)

			if len(violations) != len(tt.expectedViolations) {
				t.Errorf("%s: expected %d violations, got %d", tt.description, len(tt.expectedViolations), len(violations))
			}

			for postID, expectedPolicy := range tt.expectedViolations {
				if actualPolicy, exists := violations[postID]; !exists {
					t.Errorf("%s: expected violation for post %s with policy %s, but not found",
						tt.description, postID, expectedPolicy)
				} else if actualPolicy != expectedPolicy {
					t.Errorf("%s: expected policy %s for post %s, got %s",
						tt.description, expectedPolicy, postID, actualPolicy)
				}
			}
		})
	}
}

func TestBuildPolicyViolationMap_IstargetNilResolver(t *testing.T) {
	ctx := context.Background()

	// Test that nil resolver is handled gracefully (no panic, no violation recorded)
	t.Run("nil resolver handled gracefully", func(t *testing.T) {
		policyMap := map[string]*model.Policy{
			"post1": {
				FeedId:   "post1",
				Policies: pq.StringArray{"istarget:premium"},
			},
		}

		service := NewFeed[MockPost](&mockStore{})
		result := service.BuildPolicyViolationMap(ctx, "user1", policyMap, nil)

		// With nil resolver, the goroutine recovers from panic and returns no violation
		if len(result) != 0 {
			t.Errorf("expected no violations with nil resolver, got %v", result)
		}
	})
}

func TestBuildPolicyViolationMap_MixedPoliciesWithIstarget(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Unix()

	tests := []struct {
		name               string
		userID             string
		policyMap          map[string]*model.Policy
		userAttrs          map[string][]string
		viewCounts         map[string]int64
		expectedViolations map[string]string
		description        string
	}{
		{
			name:   "exposure passes but istarget fails",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"exposure:1000", "istarget:premium"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"basic"},
			},
			viewCounts: map[string]int64{
				"post1": 500,
			},
			expectedViolations: map[string]string{
				"post1": "istarget:premium",
			},
			description: "Should fail on istarget when exposure passes",
		},
		{
			name:   "exposure fails before istarget check",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"exposure:1000", "istarget:premium"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium"},
			},
			viewCounts: map[string]int64{
				"post1": 1500,
			},
			expectedViolations: map[string]string{
				"post1": "exposure:1000",
			},
			description: "Should fail on exposure and not check istarget",
		},
		{
			name:   "all policies pass including istarget",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId: "post1",
					Policies: pq.StringArray{
						"exposure:1000",
						"istarget:premium",
						"inexpose:" + strconv.FormatInt(now-3600, 10),
						"unexpose:" + strconv.FormatInt(now+3600, 10),
					},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium", "verified"},
			},
			viewCounts: map[string]int64{
				"post1": 500,
			},
			expectedViolations: map[string]string{},
			description:        "Post should be visible when all policies pass",
		},
		{
			name:   "time-based and istarget policies mixed",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId: "post1",
					Policies: pq.StringArray{
						"inexpose:" + strconv.FormatInt(now-3600, 10),
						"istarget:premium",
						"unexpose:" + strconv.FormatInt(now+3600, 10),
					},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"basic"},
			},
			viewCounts: map[string]int64{},
			expectedViolations: map[string]string{
				"post1": "istarget:premium",
			},
			description: "Should evaluate istarget between time-based policies",
		},
		{
			name:   "multiple posts with different policy combinations",
			userID: "user1",
			policyMap: map[string]*model.Policy{
				"post1": {
					FeedId:   "post1",
					Policies: pq.StringArray{"istarget:premium"},
				},
				"post2": {
					FeedId:   "post2",
					Policies: pq.StringArray{"exposure:1000"},
				},
				"post3": {
					FeedId:   "post3",
					Policies: pq.StringArray{"istarget:verified", "exposure:500"},
				},
			},
			userAttrs: map[string][]string{
				"user1": {"premium", "basic"},
			},
			viewCounts: map[string]int64{
				"post2": 1500,
				"post3": 300,
			},
			expectedViolations: map[string]string{
				"post2": "exposure:1000",
				"post3": "istarget:verified",
			},
			description: "Each post should be evaluated independently",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver := &mockPolicyResolver{
				userAttrs:  tt.userAttrs,
				viewCounts: tt.viewCounts,
			}

			service := NewFeed[MockPost](&mockStore{})
			violations := service.BuildPolicyViolationMap(ctx, tt.userID, tt.policyMap, resolver)

			if len(violations) != len(tt.expectedViolations) {
				t.Errorf("%s: expected %d violations, got %d\nExpected: %v\nGot: %v",
					tt.description, len(tt.expectedViolations), len(violations),
					tt.expectedViolations, violations)
			}

			for postID, expectedPolicy := range tt.expectedViolations {
				if actualPolicy, exists := violations[postID]; !exists {
					t.Errorf("%s: expected violation for post %s with policy %s, but not found",
						tt.description, postID, expectedPolicy)
				} else if actualPolicy != expectedPolicy {
					t.Errorf("%s: expected policy %s for post %s, got %s",
						tt.description, expectedPolicy, postID, actualPolicy)
				}
			}
		})
	}
}

func TestGetRelatedFeeds(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name          string
		feedID        string
		relatedFeeds  map[string][]string
		getRelatedErr error
		expectedIDs   []string
		expectedError bool
	}{
		{
			name:   "successful query with multiple relations",
			feedID: "feed123",
			relatedFeeds: map[string][]string{
				"feed123": {"feed456", "feed789", "feed012"},
			},
			expectedIDs: []string{"feed456", "feed789", "feed012"},
		},
		{
			name:        "empty result",
			feedID:      "feed123",
			expectedIDs: []string{},
		},
		{
			name:          "store returns error",
			feedID:        "feed123",
			getRelatedErr: errors.New("database error"),
			expectedError: true,
		},
		{
			name:   "feed not in map returns empty",
			feedID: "nonexistent",
			relatedFeeds: map[string][]string{
				"feed123": {"feed456"},
			},
			expectedIDs: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &mockStore{
				relatedFeeds:  tt.relatedFeeds,
				getRelatedErr: tt.getRelatedErr,
			}
			svc := NewFeed[MockPost](store)

			relatedIDs, err := svc.GetRelatedFeeds(ctx, tt.feedID)

			if tt.expectedError {
				if err == nil {
					t.Fatal("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(relatedIDs) != len(tt.expectedIDs) {
				t.Fatalf("expected %d related IDs, got %d", len(tt.expectedIDs), len(relatedIDs))
			}

			for i, expectedID := range tt.expectedIDs {
				if relatedIDs[i] != expectedID {
					t.Errorf("at index %d: expected ID %s, got %s", i, expectedID, relatedIDs[i])
				}
			}
		})
	}
}

func TestBuildPolicyViolationMapFailClosed(t *testing.T) {
	ctx := context.Background()
	svc := &Service[*MockPost]{}
	policyMap := map[string]*model.Policy{
		"p1": {Policies: []string{"exposure:5"}},
	}
	broken := &mockPolicyResolver{err: errors.New("bigquery down")}

	if got := svc.BuildPolicyViolationMap(ctx, "u", policyMap, broken); len(got) != 0 {
		t.Fatalf("fail-open default should not flag anything, got %v", got)
	}
	got := svc.BuildPolicyViolationMap(ctx, "u", policyMap, broken, model.WithFailClosed())
	if got["p1"] != "exposure:5" {
		t.Fatalf("fail-closed should flag the exposure policy, got %v", got)
	}
}

func TestBuildPolicyViolationMapFailClosedOnNilResolverPanic(t *testing.T) {
	ctx := context.Background()
	svc := &Service[*MockPost]{}
	policyMap := map[string]*model.Policy{"p1": {Policies: []string{"istarget:cardiology"}}}

	if got := svc.BuildPolicyViolationMap(ctx, "u", policyMap, nil); len(got) != 0 {
		t.Fatalf("fail-open default should swallow the panic, got %v", got)
	}
	if got := svc.BuildPolicyViolationMap(ctx, "u", policyMap, nil, model.WithFailClosed()); got["p1"] != "istarget:cardiology" {
		t.Fatalf("fail-closed should hide the feed after a panic, got %v", got)
	}
}

func coldstartTestPosts() []MockPost {
	return []MockPost{
		{id: "hot1", feedType: model.TypePost, score: 100},
		{id: "hot2", feedType: model.TypePost, score: 90},
		{id: "hot3", feedType: model.TypePost, score: 80},
		{id: "hot4", feedType: model.TypePost, score: 70},
		{id: "pin0", feedType: model.TypePost, score: 1},
		{id: "pin3", feedType: model.TypePost, score: 2},
		{id: "cold1", feedType: model.TypePost, score: 3},
		{id: "cold2", feedType: model.TypePost, score: 4},
	}
}

func indexOf(feeds model.Feeds[MockPost], id string) int {
	for i, f := range feeds {
		if f.ID == id {
			return i
		}
	}
	return -1
}

func TestGetFeedsColdstartReplacesPositionsByDefault(t *testing.T) {
	store := &mockStore{policies: []model.Policy{{FeedId: "pin0", Position: 0}, {FeedId: "pin3", Position: 3}}}
	svc := NewFeed[MockPost](store)
	ctx := context.WithValue(context.Background(), model.COLD_START_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_IDS_KEY, []string{"cold1", "cold2"})

	for n := 0; n < 50; n++ {
		feeds, err := svc.GetFeeds(ctx, coldstartTestPosts())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// Positioned feeds are ignored: every non-coldstart feed keeps its score order.
		last := -1
		for _, id := range []string{"hot1", "hot2", "hot3", "hot4", "pin3", "pin0"} {
			i := indexOf(feeds, id)
			if i <= last {
				t.Fatalf("positioned feeds should not be placed in plain coldstart mode, got %v", ids(feeds))
			}
			last = i
		}
		for _, id := range []string{"cold1", "cold2"} {
			if i := indexOf(feeds, id); i < 0 || i >= 10 {
				t.Fatalf("%s should be within the first 10 slots, got %d", id, i)
			}
		}
	}
}

func TestGetFeedsColdstartKeepPositions(t *testing.T) {
	store := &mockStore{policies: []model.Policy{{FeedId: "pin0", Position: 0}, {FeedId: "pin3", Position: 3}}}
	svc := NewFeed[MockPost](store)
	ctx := context.WithValue(context.Background(), model.COLD_START_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_KEEP_POSITIONS_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_IDS_KEY, []string{"cold1", "cold2"})

	for n := 0; n < 50; n++ {
		feeds, err := svc.GetFeeds(ctx, coldstartTestPosts())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(feeds) != 8 {
			t.Fatalf("expected 8 feeds, got %v", ids(feeds))
		}
		if feeds[0].ID != "pin0" || feeds[3].ID != "pin3" {
			t.Fatalf("positioned feeds must keep their absolute slots, got %v", ids(feeds))
		}
		for _, id := range []string{"cold1", "cold2"} {
			if i := indexOf(feeds, id); i < 0 || i >= 10 {
				t.Fatalf("%s should be within the first 10 slots, got %d", id, i)
			}
		}
		// Unpositioned, non-coldstart feeds keep their score order.
		last := -1
		for _, id := range []string{"hot1", "hot2", "hot3", "hot4"} {
			i := indexOf(feeds, id)
			if i <= last {
				t.Fatalf("hot feeds out of score order: %v", ids(feeds))
			}
			last = i
		}
	}
}

func TestGetFeedsColdstartKeepPositionsPositionWinsOverColdstart(t *testing.T) {
	store := &mockStore{policies: []model.Policy{{FeedId: "pin3", Position: 3}}}
	svc := NewFeed[MockPost](store)
	ctx := context.WithValue(context.Background(), model.COLD_START_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_KEEP_POSITIONS_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_IDS_KEY, []string{"pin3", "cold1"})

	for n := 0; n < 50; n++ {
		feeds, err := svc.GetFeeds(ctx, coldstartTestPosts())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if feeds[3].ID != "pin3" {
			t.Fatalf("a coldstart id that is also positioned must sit at its position, got %v", ids(feeds))
		}
		count := 0
		for _, f := range feeds {
			if f.ID == "pin3" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("pin3 should appear once, got %d in %v", count, ids(feeds))
		}
	}
}

func TestGetFeedsColdstartKeepPositionsStoreError(t *testing.T) {
	svc := NewFeed[MockPost](&mockStore{policiesErr: errors.New("db down")})
	ctx := context.WithValue(context.Background(), model.COLD_START_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_KEEP_POSITIONS_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_IDS_KEY, []string{"cold1"})
	if _, err := svc.GetFeeds(ctx, coldstartTestPosts()); err == nil {
		t.Fatal("expected the positions lookup error")
	}
}

// A short list used to panic when a random coldstart slot fell past its end.
func TestGetFeedsColdstartShortList(t *testing.T) {
	svc := NewFeed[MockPost](&mockStore{})
	ctx := context.WithValue(context.Background(), model.COLD_START_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_IDS_KEY, []string{"cold1", "cold2"})
	input := []MockPost{
		{id: "cold1", feedType: model.TypePost, score: 1},
		{id: "cold2", feedType: model.TypePost, score: 2},
	}
	for n := 0; n < 50; n++ {
		feeds, err := svc.GetFeeds(ctx, input)
		if err != nil || len(feeds) != 2 {
			t.Fatalf("got %v, %v", ids(feeds), err)
		}
	}
}

func TestInsertColdstartQuotaCountsOnlyListedIDs(t *testing.T) {
	svc := NewFeed[MockPost](&mockStore{})
	ctx := context.WithValue(context.Background(), model.COLD_START_IDS_KEY, []string{"x1", "x2", "x3", "x4", "x5", "x6", "c1", "c2", "c3", "c4", "c5", "c6"})
	var feeds model.Feeds[MockPost]
	for i := 0; i < 14; i++ {
		feeds = append(feeds, model.Feed[MockPost]{ID: fmt.Sprintf("h%d", i), Type: model.TypePost})
	}
	for i := 1; i <= 6; i++ {
		feeds = append(feeds, model.Feed[MockPost]{ID: fmt.Sprintf("c%d", i), Type: model.TypePost})
	}

	for n := 0; n < 50; n++ {
		got, err := svc.insertColdstart(ctx, slices.Clone(feeds))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		moved := 0
		for i, f := range got {
			if strings.HasPrefix(f.ID, "c") && i < 10 {
				moved++
			}
		}
		if moved < 5 {
			t.Fatalf("expected 5 listed coldstart feeds in the first 10 slots, got %d in %v", moved, ids(got))
		}
	}
}

func ids(feeds model.Feeds[MockPost]) []string {
	out := make([]string, len(feeds))
	for i, f := range feeds {
		out[i] = f.ID
	}
	return out
}

func TestGetFeedsUnpositionedIDsKeepScoreOrder(t *testing.T) {
	store := &mockStore{policies: []model.Policy{{FeedId: "pin0", Position: 0}, {FeedId: "pin3", Position: 3}}}
	svc := NewFeed[MockPost](store)
	ctx := context.WithValue(context.Background(), model.UNPOSITIONED_IDS_KEY, []string{"pin0"})

	feeds, err := svc.GetFeeds(ctx, coldstartTestPosts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"hot1", "hot2", "hot3", "pin3", "hot4", "cold2", "cold1", "pin0"}
	if !slices.Equal(ids(feeds), want) {
		t.Fatalf("got %v, want %v", ids(feeds), want)
	}
}

func TestGetFeedsColdstartKeepPositionsUnpositionedIDs(t *testing.T) {
	store := &mockStore{policies: []model.Policy{{FeedId: "pin0", Position: 0}, {FeedId: "pin3", Position: 3}}}
	svc := NewFeed[MockPost](store)
	ctx := context.WithValue(context.Background(), model.COLD_START_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_KEEP_POSITIONS_KEY, true)
	ctx = context.WithValue(ctx, model.COLD_START_IDS_KEY, []string{"cold1"})
	ctx = context.WithValue(ctx, model.UNPOSITIONED_IDS_KEY, []string{"pin0"})

	for n := 0; n < 50; n++ {
		feeds, err := svc.GetFeeds(ctx, coldstartTestPosts())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if feeds[3].ID != "pin3" {
			t.Fatalf("pin3 must keep slot 3, got %v", ids(feeds))
		}
		if indexOf(feeds, "pin0") <= indexOf(feeds, "hot4") {
			t.Fatalf("pin0 is unpositioned and must follow its score, got %v", ids(feeds))
		}
	}
}

func overrideCtx(overrides map[string]int) context.Context {
	return context.WithValue(context.Background(), model.POSITION_OVERRIDES_KEY, overrides)
}

func mustGetFeeds(t *testing.T, svc *Service[MockPost], ctx context.Context, posts []MockPost) []string {
	t.Helper()
	feeds, err := svc.GetFeeds(ctx, posts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return ids(feeds)
}

func pinStore(policies ...model.Policy) *mockStore {
	return &mockStore{policies: policies}
}

func assertUnique(t *testing.T, got []string) {
	t.Helper()
	seen := make(map[string]bool, len(got))
	for _, id := range got {
		if seen[id] {
			t.Fatalf("%s appears more than once in %v", id, got)
		}
		seen[id] = true
	}
}

func TestGetFeedsNoOverrideRegression(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin0", Position: 0}, model.Policy{FeedId: "pin3", Position: 3}))
	want := []string{"pin0", "hot1", "hot2", "pin3", "hot3", "hot4", "cold2", "cold1"}
	if got := mustGetFeeds(t, svc, context.Background(), coldstartTestPosts()); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	mistyped := context.WithValue(context.Background(), model.POSITION_OVERRIDES_KEY, map[string]string{"hot4": "2"})
	if got := mustGetFeeds(t, svc, mistyped, coldstartTestPosts()); !slices.Equal(got, want) {
		t.Fatalf("a mistyped override must be ignored, got %v", got)
	}
	if got := mustGetFeeds(t, svc, overrideCtx(map[string]int{}), coldstartTestPosts()); !slices.Equal(got, want) {
		t.Fatalf("an empty override must be ignored, got %v", got)
	}
}

func TestGetFeedsOverrideRotationSlot(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "rot-uuid", FeedType: "post_rotation", Position: 2}))
	got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot4": 2}), coldstartTestPosts())
	want := []string{"hot1", "hot2", "hot4", "hot3", "cold2", "cold1", "pin3", "pin0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGetFeedsOverrideMissingID(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin0", Position: 0}, model.Policy{FeedId: "pin3", Position: 3}))
	base := mustGetFeeds(t, svc, context.Background(), coldstartTestPosts())
	if got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"missing": 2}), coldstartTestPosts()); !slices.Equal(got, base) {
		t.Fatalf("got %v, want %v", got, base)
	}
}

func TestGetFeedsOverrideWinsOverFeedTablePosition(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin3", Position: 3}))
	got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"pin3": 1}), coldstartTestPosts())
	want := []string{"hot1", "pin3", "hot2", "hot3", "hot4", "cold2", "cold1", "pin0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGetFeedsOverrideTakesSlotFromPinned(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin0", Position: 0}))
	got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot4": 0}), coldstartTestPosts())
	want := []string{"hot4", "pin0", "hot1", "hot2", "hot3", "cold2", "cold1", "pin3"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGetFeedsOverrideShiftsChainedPins(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin2", Position: 2}, model.Policy{FeedId: "pin3", Position: 3}))
	posts := append(coldstartTestPosts(), MockPost{id: "pin2", feedType: model.TypePost, score: 0.5})
	got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot4": 2}), posts)
	want := []string{"hot1", "hot2", "hot4", "pin2", "pin3", "hot3", "cold2", "cold1", "pin0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGetFeedsOverrideWithUnpositionedPin(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin0", Position: 0}, model.Policy{FeedId: "pin3", Position: 3}))
	ctx := context.WithValue(overrideCtx(map[string]int{"hot4": 2}), model.UNPOSITIONED_IDS_KEY, []string{"pin0"})
	got := mustGetFeeds(t, svc, ctx, coldstartTestPosts())
	want := []string{"hot1", "hot2", "hot4", "pin3", "hot3", "cold2", "cold1", "pin0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGetFeedsOverrideWinsOverUnpositioned(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "hot4", Position: 5}))
	ctx := context.WithValue(overrideCtx(map[string]int{"hot4": 2}), model.UNPOSITIONED_IDS_KEY, []string{"hot4"})
	got := mustGetFeeds(t, svc, ctx, coldstartTestPosts())
	want := []string{"hot1", "hot2", "hot4", "hot3", "cold2", "cold1", "pin3", "pin0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGetFeedsOverrideColdstartKeepPositions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		overrides map[string]int
		at2       string
	}{
		{"hot4 override", map[string]int{"hot4": 2}, "hot4"},
		{"coldstart id override", map[string]int{"cold1": 2}, "cold1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin3", Position: 3}))
			ctx := context.WithValue(overrideCtx(tc.overrides), model.COLD_START_KEY, true)
			ctx = context.WithValue(ctx, model.COLD_START_KEEP_POSITIONS_KEY, true)
			ctx = context.WithValue(ctx, model.COLD_START_IDS_KEY, []string{"cold1"})
			for n := 0; n < 50; n++ {
				got := mustGetFeeds(t, svc, ctx, coldstartTestPosts())
				if len(got) != 8 || got[2] != tc.at2 || got[3] != "pin3" {
					t.Fatalf("unexpected order %v", got)
				}
				assertUnique(t, got)
			}
		})
	}
}

func TestGetFeedsOverrideIgnoredInPlainColdstart(t *testing.T) {
	svc := NewFeed[MockPost](&mockStore{})
	ctx := context.WithValue(context.Background(), model.COLD_START_KEY, true)
	base := mustGetFeeds(t, svc, ctx, coldstartTestPosts())
	got := mustGetFeeds(t, svc, context.WithValue(ctx, model.POSITION_OVERRIDES_KEY, map[string]int{"hot4": 2}), coldstartTestPosts())
	if !slices.Equal(got, base) {
		t.Fatalf("got %v, want %v", got, base)
	}
	if got[2] == "hot4" {
		t.Fatalf("override must be ignored in plain coldstart, got %v", got)
	}
}

func TestGetFeedsOverrideSameSlotKeepsScoreOrder(t *testing.T) {
	svc := NewFeed[MockPost](&mockStore{})
	want := []string{"hot3", "hot1", "hot2", "hot4", "cold2", "cold1", "pin3", "pin0"}
	for n := 0; n < 50; n++ {
		got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot1": 1, "hot2": 1}), coldstartTestPosts())
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestGetFeedsOverrideNegativeIgnored(t *testing.T) {
	svc := NewFeed[MockPost](&mockStore{})
	posts := append(coldstartTestPosts(), MockPost{id: "hot5", feedType: model.TypePost, score: 60})
	got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot4": -1, "hot5": 2}), posts)
	want := []string{"hot1", "hot2", "hot5", "hot3", "hot4", "cold2", "cold1", "pin3", "pin0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	base := mustGetFeeds(t, svc, context.Background(), posts)
	if only := mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot4": -1}), posts); !slices.Equal(only, base) {
		t.Fatalf("got %v, want %v", only, base)
	}
}

func TestGetFeedsOverridePastEnd(t *testing.T) {
	svc := NewFeed[MockPost](pinStore(model.Policy{FeedId: "pin0", Position: 0}))
	got := mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot4": 99}), coldstartTestPosts())
	if len(got) != 8 || got[len(got)-1] != "hot4" || got[0] != "pin0" {
		t.Fatalf("hot4 should be last, got %v", got)
	}
}

func TestGetFeedsOverrideStoreError(t *testing.T) {
	want := errors.New("db down")
	svc := NewFeed[MockPost](&mockStore{policiesErr: want})
	if _, err := svc.GetFeeds(overrideCtx(map[string]int{"hot4": 2}), coldstartTestPosts()); !errors.Is(err, want) {
		t.Fatalf("expected %v, got %v", want, err)
	}
}

func TestPlacePositionedOverrideArrangeError(t *testing.T) {
	want := errors.New("coldstart down")
	svc := NewFeed[MockPost](&mockStore{})
	feeds := model.Feeds[MockPost]{{ID: "hot4"}, {ID: "hot1"}}
	_, err := svc.placePositioned(overrideCtx(map[string]int{"hot4": 0}), feeds, func(context.Context, model.Feeds[MockPost]) (model.Feeds[MockPost], error) {
		return nil, want
	})
	if !errors.Is(err, want) {
		t.Fatalf("expected %v, got %v", want, err)
	}
}

func TestGetFeedsOverrideQueriesPoliciesOnce(t *testing.T) {
	store := pinStore(model.Policy{FeedId: "pin0", Position: 0}, model.Policy{FeedId: "pin3", Position: 3})
	svc := NewFeed[MockPost](store)
	mustGetFeeds(t, svc, overrideCtx(map[string]int{"hot1": 1, "hot2": 1, "hot4": 2, "pin3": 0}), coldstartTestPosts())
	if store.policiesCalls != 1 {
		t.Fatalf("expected 1 GetPolicies call, got %d", store.policiesCalls)
	}
}

func TestGetFeedsOverrideLargeInput(t *testing.T) {
	const total, overridden = 20000, 2000
	posts := make([]MockPost, total)
	policies := make([]model.Policy, 0, overridden)
	overrides := make(map[string]int, overridden)
	for i := range posts {
		id := fmt.Sprintf("p%05d", i)
		posts[i] = MockPost{id: id, feedType: model.TypePost, score: float64(total - i)}
		if i%10 == 0 {
			overrides[id] = 0
			policies = append(policies, model.Policy{FeedId: id, Position: total - i})
		}
	}
	svc := NewFeed[MockPost](pinStore(policies...))
	got := mustGetFeeds(t, svc, overrideCtx(overrides), posts)
	if len(got) != total {
		t.Fatalf("expected %d feeds, got %d", total, len(got))
	}
	for i := 0; i < overridden; i++ {
		if want := fmt.Sprintf("p%05d", i*10); got[i] != want {
			t.Fatalf("slot %d: got %s, want %s", i, got[i], want)
		}
	}
}
