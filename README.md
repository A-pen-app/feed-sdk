# Feed SDK

[![Tests](https://github.com/A-pen-app/feed-sdk/actions/workflows/test.yml/badge.svg)](https://github.com/A-pen-app/feed-sdk/actions/workflows/test.yml)
[![Lint](https://github.com/A-pen-app/feed-sdk/actions/workflows/lint.yml/badge.svg)](https://github.com/A-pen-app/feed-sdk/actions/workflows/lint.yml)

A Go SDK for managing content feeds with policy-based filtering and positioning.

## Installation

```bash
go get github.com/A-pen-app/feed-sdk
```

## Features

- Feed aggregation and sorting based on scoring
- Policy enforcement for feed visibility
- Feed positioning and reordering
- Policy violation detection to filter feeds
- Database persistence for feed policies
- Feed relations for linking related content
- Auto-creation of database tables on initialization

## Feed Types

The SDK supports the following feed types:

| Type | Constant | Description |
|------|----------|-------------|
| `post` | `model.TypePost` | Single post content |
| `posts` | `model.TypePosts` | Collection of posts |
| `banners` | `model.TypeBanners` | Banner content |
| `chat` | `model.TypeChat` | Chat content |

## Usage

### Basic Setup

```go
import (
    "github.com/A-pen-app/feed-sdk/model"
    "github.com/A-pen-app/feed-sdk/service"
    "github.com/A-pen-app/feed-sdk/store"
    "github.com/jmoiron/sqlx"
)

// Your data type must implement model.Scorable interface
type Post struct {
    ID    string
    Title string
    score float64
}

func (p Post) GetID() string            { return p.ID }
func (p Post) Feedtype() model.FeedType { return model.TypePost }
func (p Post) Score() float64           { return p.score }

// Initialize the service
db := sqlx.MustConnect("postgres", "postgresql://user:pass@host/db")
feedStore := store.NewFeed(db)  // auto-creates feed and feed_relation tables
feedService := service.NewFeed[Post](feedStore)
```

### Get Sorted Feeds

```go
posts := []Post{
    {ID: "1", Title: "First", score: 10.0},
    {ID: "2", Title: "Second", score: 20.0},
}

// Returns feeds sorted by score (descending), with positioned feeds placed accordingly
feeds, err := feedService.GetFeeds(ctx, posts)
```

### Position Feeds

```go
// Pin a feed to position 0
err := feedService.PatchFeed(ctx, "post123", model.TypePost, 0)

// Get all positions (for displaying available slots)
positions, err := feedService.GetPolicies(ctx, 10)

// Remove a feed from its position
err := feedService.DeleteFeed(ctx, "post123")
```

### Context Keys

`GetFeeds` reads these optional keys from `ctx`. A value of the wrong type is treated as absent. Slots are 0-based indexes into the returned slice, the same as `feed.position`.

| Key | Type | Purpose |
|-----|------|---------|
| `model.COLD_START_KEY` | `bool` | Coldstart mode: up to 5 coldstart feeds are moved to random slots among the first 10. Without `COLD_START_KEEP_POSITIONS_KEY` the feed table positions and `POSITION_OVERRIDES_KEY` are ignored and every other feed keeps its score order. |
| `model.COLD_START_IDS_KEY` | `[]string` | Coldstart feed ids chosen by the caller; falls back to the `feed_coldstart` table when absent or empty. |
| `model.COLD_START_KEEP_POSITIONS_KEY` | `bool` | With `COLD_START_KEY`, coldstart feeds are mixed into the unpositioned feeds first, then positioned and overridden feeds take their slots, so coldstart never pushes them. A coldstart id that is positioned or overridden is placed by its slot. |
| `model.UNPOSITIONED_IDS_KEY` | `[]string` | Feed ids that keep their score order although the feed table gives them a position (e.g. a pinned post past its daily cap). Applies only to feed table positions, not to `POSITION_OVERRIDES_KEY`. |
| `model.POSITION_OVERRIDES_KEY` | `map[string]int` | Feed id → slot for this call only. See below. |

`POSITION_OVERRIDES_KEY` rules:

- An override wins over the feed's own feed table position and over `UNPOSITIONED_IDS_KEY`; the feed appears once, at the override slot.
- Entries with a negative slot, or whose id is not in the list, are ignored; the other entries still apply. Without any valid entry the result is the same as not passing the key.
- Feeds that target the same slot are placed in order: lower slot first, then overrides before feed table positions, then score order. Each one goes to `max(its slot, previous feed's slot + 1)`, so a feed pushed off a slot moves to the next one and may push the next positioned feed further down. All feeds are kept.
- A slot past the end of the list appends the feed at the end.
- Ignored when `COLD_START_KEY` is true without `COLD_START_KEEP_POSITIONS_KEY`.

Example: a rotation slot is a feed table row at position 2 whose `feed_id` is its own uuid (`feed_type = post_rotation`), so it never matches a post. The caller picks the post for that slot and passes the row's position:

```go
ctx = context.WithValue(ctx, model.POSITION_OVERRIDES_KEY, map[string]int{"post123": 2})
feeds, err := feedService.GetFeeds(ctx, posts) // feeds[2].ID == "post123"
```

### Feed Relations

```go
// Get related feeds for a given feed
relatedFeedIDs, err := feedService.GetRelatedFeeds(ctx, "post123")
```

### Policy Enforcement

To enforce policies, implement the `PolicyResolver` interface:

```go
type PolicyResolver interface {
    GetPostViewCount(ctx context.Context, postID string, uniqueUser bool, duration int64) (int64, error)
    GetViewerPostViewCount(ctx context.Context, postID, userID string) (int64, error)
    GetUserAttribute(ctx context.Context, userID string) ([]string, error)
}
```

Two policy types need more than that and look for optional interfaces on the same
resolver value. A resolver without them simply never enforces those policies, so an
app can upgrade the SDK before it can answer them:

```go
type ExposureResolver interface { // dailycap
    GetViewerTodayExposure(ctx context.Context, feedID, userID string) (int64, error)
}
type AudienceResolver interface { // audience
    IsViewerInAudience(ctx context.Context, userID string, packIDs []string) (bool, error)
}
```

Then build a violation map:

```go
violations := feedService.BuildPolicyViolationMap(ctx, userID, policyMap, resolver)
// violations is map[feedID]violatedPolicy - feeds in the map should be filtered out
```

## Policy Types

The SDK supports the following policy types for controlling feed visibility:

| Policy | Format | Description |
|--------|--------|-------------|
| `exposure` | `exposure:{limit}[:distinct][:duration:{seconds}]` | Limits total view count. Optional `distinct` for unique users, `duration` for time window. |
| `istheone` | `istheone:{limit}:{userId}` | Limits view count for a specific user. |
| `inexpose` | `inexpose:{timestamp}` | Feed becomes visible after the specified Unix timestamp |
| `unexpose` | `unexpose:{timestamp}` | Feed becomes hidden after the specified Unix timestamp |
| `istarget` | `istarget:{attribute}[:{attribute}...]` | Feed is only visible to users holding **at least one** of the listed attributes. Matched case-insensitively against `GetUserAttribute`, since the policy format constraint only accepts lower-case params. |
| `dailycap` | `dailycap:{n}` (1–10) | Hidden from a viewer who has already seen the feed `n` times today (Asia/Taipei day, per `GetViewerTodayExposure`). Needs `ExposureResolver`. |
| `audience` | `audience:{packId}[:{packId}...]` | Visible only to viewers inside **at least one** of the listed audience packs (`IsViewerInAudience`). Needs `AudienceResolver`. |

### Policy Examples

```
exposure:1000                              # Max 1000 total views
exposure:1000:distinct                     # Max 1000 unique users
exposure:1000:distinct:duration:3600       # Max 1000 unique users per hour
istheone:5:user123                         # Max 5 views for user "user123"
inexpose:1735689600                        # Hidden until Jan 1, 2025
unexpose:1735689600                        # Visible until Jan 1, 2025
istarget:premium                           # Only for users with "premium" attribute
istarget:cardiology:neurology              # Users with either attribute (OR)
dailycap:2                                 # Each viewer sees it at most twice a day
audience:9f1c...:2b7d...                   # Only viewers in either audience pack (OR)
```

Alternatives inside one `istarget` are ORed; separate `istarget` policies are ANDed
with each other and with every other policy. So

```
istarget:cardiology:neurology
istarget:male
```

reads as `(cardiology OR neurology) AND male`.

### Helper Policies

These are used as modifiers for the `exposure` policy:

- `distinct` - Counts unique users instead of total views
- `duration` - Specifies a time window in seconds for counting views

## Database Schema

The SDK automatically creates the required tables on initialization. The schemas are:

### Feed Table

```sql
CREATE TABLE IF NOT EXISTS feed (
    feed_id uuid NOT NULL,
    position integer NOT NULL DEFAULT 0,
    feed_type character varying(20) NOT NULL DEFAULT 'banners'::character varying,
    policies text[] NOT NULL DEFAULT ARRAY[]::text[],
    CONSTRAINT feed_pkey PRIMARY KEY (feed_id),
    CONSTRAINT feed_position_position1_key UNIQUE (position) INCLUDE (position)
);
```

A trigger validates policy format on insert/update, ensuring policies match the pattern `{policy_type}:{params}` where params can contain lowercase letters, numbers, colons, underscores, and hyphens.

### Feed Relation Table

```sql
CREATE TABLE IF NOT EXISTS feed_relation (
    feed_id uuid NOT NULL,
    related_feed_id uuid NOT NULL,
    policies text[] NOT NULL DEFAULT ARRAY[]::text[],
    CONSTRAINT feed_relation_pkey PRIMARY KEY (feed_id, related_feed_id),
    CONSTRAINT feed_relation_feed_id_fkey FOREIGN KEY (feed_id) REFERENCES feed(feed_id) ON DELETE CASCADE,
    CONSTRAINT feed_relation_related_feed_id_fkey FOREIGN KEY (related_feed_id) REFERENCES feed(feed_id) ON DELETE CASCADE
);
```

### Feed Changelog Table

The SDK automatically tracks all changes to feeds in a changelog table:

```sql
CREATE TABLE IF NOT EXISTS feed_changelog (
    id SERIAL PRIMARY KEY,
    feed_id uuid NOT NULL,
    change_type character varying(20) NOT NULL,
    old_feed_type character varying(20),
    new_feed_type character varying(20),
    old_position integer,
    new_position integer,
    old_policies text[],
    new_policies text[],
    changed_at timestamp NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')
);
```

Change types tracked:
- `INSERT` - New feed created
- `DELETE` - Feed deleted
- `UPDATE` - Feed type or position changed
- `POLICY_ADD` - Policy added to feed
- `POLICY_DELETE` - Policy removed from feed
- `POLICY_MODIFY` - Policy modified (same count, different content)

## Testing

Run the unit tests:

```bash
# Run all tests
go test ./...

# Run tests with coverage
go test ./... -cover

# Run tests with verbose output
go test ./... -v

# Generate coverage report
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out
```

Current test coverage: model 69.7%, service 97.8%, store 100%

## CI/CD

This project uses GitHub Actions for continuous integration:

- **Tests**: Automatically run on push to `main` and on pull requests
- **Lint**: Code quality checks using golangci-lint
- **Coverage**: Minimum 80% coverage required to pass
