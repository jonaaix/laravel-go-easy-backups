package easybackups

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/number"
	"go.laravel.com/schedule"

	"github.com/jonaaix/laravel-go-easy-backups/internal/inventory"
)

const (
	recentBackups     = 5
	statusTimeLayout  = "2006-01-02 15:04"
	scheduledTaskName = "easy-backups"
)

var scheduledLimit = regexp.MustCompile(`-(max-(?:remote|local)-(?:backups|days))[= "']+(\d+)`)

type statusCommand struct {
	limits map[string]*int
}

func (*statusCommand) Name() string {
	return "easy-backups:status"
}

func (*statusCommand) Description() string {
	return "Show the health of the database backups"
}

func (cmd *statusCommand) Flags(flags *flag.FlagSet) {
	cmd.limits = map[string]*int{}
	for _, name := range []string{"max-remote-backups", "max-remote-days", "max-local-backups", "max-local-days"} {
		cmd.limits[name] = flags.Int(name, 0, "preview the clean-up with the limit `N` (default: from the scheduled command)")
	}
}

func (cmd *statusCommand) Run(ctx context.Context, c *console.Console) error {
	tasks, err := From(ctx).scheduledBackups(ctx)
	if err != nil {
		return err
	}
	limits := cmd.effectiveLimits(tasks)
	report := &statusReport{console: c, now: date.Now(ctx).UTC()}

	c.Markup(fmt.Sprintf("<options=bold>Easy Backups status</>  %s, %s UTC", console.Escape(string(config.From(ctx).App.Env)), report.now.Format(statusTimeLayout)))
	report.place(ctx, "Local", databaseBackups(ctx, true), inventory.Retention{Backups: limits["max-local-backups"], Days: limits["max-local-days"]})
	report.place(ctx, "Remote", databaseBackups(ctx, false), inventory.Retention{Backups: limits["max-remote-backups"], Days: limits["max-remote-days"]})
	report.schedule(tasks)
	report.verdict()

	return nil
}

func (cmd *statusCommand) effectiveLimits(tasks []schedule.Listed) map[string]int {
	limits := map[string]int{}
	for _, task := range tasks {
		for _, match := range scheduledLimit.FindAllStringSubmatch(task.CommandLine("app"), -1) {
			if limit, err := strconv.Atoi(match[2]); err == nil {
				limits[match[1]] = max(limits[match[1]], limit)
			}
		}
	}
	for name, limit := range cmd.limits {
		if *limit > 0 {
			limits[name] = *limit
		}
	}

	return limits
}

func (e *EasyBackups) scheduledBackups(ctx context.Context) ([]schedule.Listed, error) {
	if e.schedule == nil {
		return nil, nil
	}
	tasks, err := e.schedule.List(ctx, date.Now(ctx).UTC())
	if err != nil {
		return nil, fmt.Errorf("the schedule couldn't be read: %w", err)
	}

	return slices.DeleteFunc(tasks, func(task schedule.Listed) bool {
		return !strings.Contains(task.Name+" "+task.CommandLine("app"), scheduledTaskName)
	}), nil
}

type statusReport struct {
	console  *console.Console
	now      time.Time
	warnings int
}

func (r *statusReport) place(ctx context.Context, label string, place backupPlace, retention inventory.Retention) {
	err := requireDisk(ctx, place.disk)
	var backups []inventory.Entry
	if err == nil {
		backups, err = place.list(ctx)
	}

	r.console.NewLine()
	r.console.Markup(fmt.Sprintf("<options=bold>%s</>  disk %q in %s", label, console.Escape(place.disk), console.Escape(place.directory)))
	switch {
	case err != nil:
		r.warn("Disk", err.Error())

		return
	case len(backups) == 0:
		r.warn("Backups", "none")

		return
	}

	r.ok("Backups", fmt.Sprintf("%d, %s in total", len(backups), number.FileSize(inventory.TotalSize(backups))))
	r.cadence(backups)
	r.size(backups)
	r.growth(backups)
	r.retention(strings.ToLower(label), backups, retention)
	r.console.Table(backupColumns(), backupRows(ctx, backups[:min(len(backups), recentBackups)]))
}

func (r *statusReport) cadence(backups []inventory.Entry) {
	cadence, ok := inventory.CadenceOf(backups)
	if !ok {
		r.unknown("Interval", "not enough backups")

		return
	}

	interval := fmt.Sprintf("usually %s, %s on average", hours(cadence.Median), hours(cadence.Average))
	if cadence.Suspicious {
		r.warn("Interval", fmt.Sprintf("%s; the largest gap is %s, from %s to %s", interval, hours(cadence.Largest),
			cadence.From.UTC().Format(statusTimeLayout), cadence.To.UTC().Format(statusTimeLayout)))

		return
	}
	r.ok("Interval", interval)
}

func (r *statusReport) size(backups []inventory.Entry) {
	size, ok := inventory.CompareLatestSize(backups)
	if !ok {
		r.unknown("Size", "not enough backups")

		return
	}

	comparison := fmt.Sprintf("%s, %+.1f%% against the usual %s of the previous %d", number.FileSize(size.Latest), size.Percent, number.FileSize(size.Median), size.Compared)
	switch {
	case size.Shrunk:
		r.warn("Size", comparison+"; the latest backup is unexpectedly small")
	case size.Spiked:
		r.warn("Size", comparison+"; the latest backup is unexpectedly large")
	default:
		r.ok("Size", comparison)
	}
}

func (r *statusReport) growth(backups []inventory.Entry) {
	growth, ok := inventory.GrowthOf(backups)
	if !ok {
		r.unknown("Growth", "not enough backups")

		return
	}
	r.ok("Growth", fmt.Sprintf("about %.1f backups and %s a month, before old ones are deleted", growth.BackupsPerMonth, number.FileSize(growth.BytesPerMonth)))
}

// A clean-up looks at one directory at a time, so the preview does the same.
func (r *statusReport) retention(place string, backups []inventory.Entry, retention inventory.Retention) {
	if !retention.Enabled() {
		r.unknown("Clean-up", fmt.Sprintf("no limit found; preview one with --max-%s-backups or --max-%s-days", place, place))

		return
	}

	directories := map[string][]inventory.Entry{}
	for _, backup := range backups {
		directory := path.Dir(backup.Path)
		directories[directory] = append(directories[directory], backup)
	}
	for _, directory := range slices.Sorted(maps.Keys(directories)) {
		expired := retention.Expired(directories[directory], r.now)
		r.ok("Clean-up", fmt.Sprintf("the next one deletes %d, %s, in %s", len(expired), number.FileSize(inventory.TotalSize(expired)), directory))
	}
}

func (r *statusReport) schedule(tasks []schedule.Listed) {
	r.console.NewLine()
	r.console.Markup("<options=bold>Schedule</>")
	if len(tasks) == 0 {
		r.warn("Backups", "not scheduled")

		return
	}
	for _, task := range tasks {
		next := "never"
		if !task.Next.IsZero() {
			next = task.Next.UTC().Format(statusTimeLayout) + " UTC"
		}
		r.ok("Next run", fmt.Sprintf("%s: %s", next, task.Name))
	}
}

func (r *statusReport) verdict() {
	r.console.NewLine()
	if r.warnings == 0 {
		r.console.Markup("<fg=green>✔ No issues found</>")

		return
	}
	r.console.Markup(fmt.Sprintf("<fg=yellow>! Issues found: %d</>", r.warnings))
}

func (r *statusReport) ok(label, value string) {
	r.signal("<fg=green>✔</>", label, value)
}

func (r *statusReport) unknown(label, value string) {
	r.signal("<fg=gray>-</>", label, value)
}

func (r *statusReport) warn(label, value string) {
	r.warnings++
	r.signal("<fg=yellow>!</>", label, value)
}

func (r *statusReport) signal(icon, label, value string) {
	r.console.Markup(fmt.Sprintf("  %s %-9s %s", icon, label, console.Escape(value)))
}

func hours(d time.Duration) string {
	return fmt.Sprintf("%.1f h", d.Hours())
}
