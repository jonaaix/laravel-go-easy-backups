package inventory

import (
	"slices"
	"testing"
	"time"
)

func TestFindsExpiredBackups(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	entries := []Entry{
		{Path: "today", LastModified: now},
		{Path: "yesterday", LastModified: now.AddDate(0, 0, -1)},
		{Path: "exactly-a-week", LastModified: now.AddDate(0, 0, -7)},
		{Path: "last-month", LastModified: now.AddDate(0, -1, 0)},
		{Path: "no-date"},
	}

	for name, test := range map[string]struct {
		retention Retention
		expired   []string
	}{
		"no limit":  {Retention{}, nil},
		"days":      {Retention{Days: 7}, []string{"last-month"}},
		"count":     {Retention{Backups: 1}, []string{"yesterday", "exactly-a-week", "last-month"}},
		"both":      {Retention{Days: 7, Backups: 2}, []string{"exactly-a-week", "last-month"}},
		"large":     {Retention{Backups: 10}, nil},
		"every day": {Retention{Days: 1}, []string{"exactly-a-week", "last-month"}},
	} {
		t.Run(name, func(t *testing.T) {
			var expired []string
			for _, entry := range test.retention.Expired(entries, now) {
				expired = append(expired, entry.Path)
			}
			if !slices.Equal(expired, test.expired) {
				t.Errorf("got %v, want %v", expired, test.expired)
			}
		})
	}
}
