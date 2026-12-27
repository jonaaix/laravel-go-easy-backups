package inventory

import (
	"testing"
	"time"
)

func daily(sizes ...int64) []Entry {
	newest := time.Date(2026, 6, 15, 2, 0, 0, 0, time.UTC)
	entries := make([]Entry, len(sizes))
	for i, size := range sizes {
		entries[i] = Entry{Size: size, LastModified: newest.AddDate(0, 0, -i)}
	}

	return entries
}

func TestMeasuresTheCadence(t *testing.T) {
	regular, ok := CadenceOf(daily(1, 1, 1, 1))
	if !ok || regular.Median != 24*time.Hour || regular.Average != 24*time.Hour || regular.Suspicious {
		t.Errorf("unexpected cadence: %+v", regular)
	}

	entries := daily(1, 1, 1, 1, 1, 1)
	missed, _ := CadenceOf(append(entries[:2:2], entries[3:]...))
	if !missed.Suspicious || missed.Largest != 48*time.Hour || !missed.From.Equal(entries[3].LastModified) || !missed.To.Equal(entries[1].LastModified) {
		t.Errorf("unexpected cadence: %+v", missed)
	}

	if _, ok := CadenceOf(daily(1)); ok {
		t.Error("one backup has no cadence")
	}
}

func TestComparesTheLatestSize(t *testing.T) {
	for name, test := range map[string]struct {
		sizes          []int64
		shrunk, spiked bool
	}{
		"steady": {[]int64{100, 100, 90}, false, false},
		"limit":  {[]int64{75, 100, 100}, false, false},
		"small":  {[]int64{74, 100, 100}, true, false},
		"double": {[]int64{200, 100, 100}, false, false},
		"large":  {[]int64{201, 100, 100}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := CompareLatestSize(daily(test.sizes...))
			if !ok || got.Shrunk != test.shrunk || got.Spiked != test.spiked {
				t.Errorf("unexpected comparison: %+v", got)
			}
		})
	}

	many := make([]int64, 20)
	for i := range many {
		many[i] = 100
	}
	if got, _ := CompareLatestSize(daily(many...)); got.Compared != 10 {
		t.Errorf("compared with %d backups", got.Compared)
	}
	for _, sizes := range [][]int64{{100, 100}, {100, 0, 0}} {
		if _, ok := CompareLatestSize(daily(sizes...)); ok {
			t.Errorf("%v have no baseline", sizes)
		}
	}
}

func TestProjectsGrowth(t *testing.T) {
	growth, ok := GrowthOf(daily(300, 100, 200))
	if !ok || growth.BytesPerMonth != 6083 || growth.BackupsPerMonth < 30.4 || growth.BackupsPerMonth > 30.5 {
		t.Errorf("unexpected growth: %+v", growth)
	}
	same := daily(1, 1)
	same[1].LastModified = same[0].LastModified
	if _, ok := GrowthOf(same); ok {
		t.Error("backups of the same moment have no growth")
	}
}
