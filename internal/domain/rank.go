package domain

import "time"

// RankPoint records when OpenDota observed a medal.
type RankPoint struct {
	ObservedAt time.Time
	Tier       int
}

type RankSummary struct {
	StartTier   int
	EndTier     int
	Changes     int
	SyncedAt    *time.Time
	SyncPending bool
}
