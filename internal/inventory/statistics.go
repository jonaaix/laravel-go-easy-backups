package inventory

import (
	"slices"
	"time"
)

const (
	shrinkRatio     = 0.75
	spikeRatio      = 2.0
	suspiciousGap   = 2.0
	baselineBackups = 10
	hoursPerMonth   = 730
)

type Cadence struct {
	Median     time.Duration
	Average    time.Duration
	Largest    time.Duration
	From       time.Time
	To         time.Time
	Suspicious bool
}

type SizeComparison struct {
	Latest   int64
	Median   int64
	Compared int
	Percent  float64
	Shrunk   bool
	Spiked   bool
}

type Growth struct {
	BackupsPerMonth float64
	BytesPerMonth   int64
}

func CadenceOf(newestFirst []Entry) (Cadence, bool) {
	if len(newestFirst) < 2 {
		return Cadence{}, false
	}

	var cadence Cadence
	var gaps []time.Duration
	var total time.Duration
	for i := len(newestFirst) - 1; i > 0; i-- {
		older, newer := newestFirst[i].LastModified, newestFirst[i-1].LastModified
		gap := newer.Sub(older)
		gaps = append(gaps, gap)
		total += gap
		if len(gaps) == 1 || gap > cadence.Largest {
			cadence.Largest, cadence.From, cadence.To = gap, older, newer
		}
	}
	cadence.Median = median(gaps)
	cadence.Average = total / time.Duration(len(gaps))
	cadence.Suspicious = cadence.Median > 0 && float64(cadence.Largest) >= float64(cadence.Median)*suspiciousGap

	return cadence, true
}

func CompareLatestSize(newestFirst []Entry) (SizeComparison, bool) {
	if len(newestFirst) < 3 {
		return SizeComparison{}, false
	}
	previous := sizes(newestFirst[1:min(len(newestFirst), baselineBackups+1)])
	usual := median(previous)
	if usual <= 0 {
		return SizeComparison{}, false
	}
	ratio := float64(newestFirst[0].Size) / float64(usual)

	return SizeComparison{
		Latest:   newestFirst[0].Size,
		Median:   usual,
		Compared: len(previous),
		Percent:  (ratio - 1) * 100,
		Shrunk:   ratio < shrinkRatio,
		Spiked:   ratio > spikeRatio,
	}, true
}

func GrowthOf(newestFirst []Entry) (Growth, bool) {
	cadence, ok := CadenceOf(newestFirst)
	if !ok || cadence.Median <= 0 {
		return Growth{}, false
	}
	perMonth := hoursPerMonth / cadence.Median.Hours()

	return Growth{BackupsPerMonth: perMonth, BytesPerMonth: int64(perMonth * float64(median(sizes(newestFirst))))}, true
}

func TotalSize(entries []Entry) int64 {
	var total int64
	for _, entry := range entries {
		total += entry.Size
	}

	return total
}

func sizes(entries []Entry) []int64 {
	all := make([]int64, len(entries))
	for i, entry := range entries {
		all[i] = entry.Size
	}

	return all
}

func median[T ~int64](values []T) T {
	sorted := slices.Sorted(slices.Values(values))
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}

	return (sorted[middle-1] + sorted[middle]) / 2
}
