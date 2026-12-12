package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

const (
	// Hourly vitals arrive once an hour, so checking more often than this
	// only repeats the same numbers.
	defaultWatchInterval = time.Hour
	minWatchInterval     = 10 * time.Minute
	// Google Play can omit hours with too few users. Look back at least
	// this far and extend to the previous query if it was longer ago.
	watchLookbackHours = 6
)

// watchLimit is one rate limit a watch checks, with what the checks found.
type watchLimit struct {
	set    play.MetricSet
	metric string
	given  string
	limit  *big.Rat

	lastEnd play.DateTime // query boundary to resume from
	since   string        // first watched hour, inclusive
	checked bool          // at least one check had enough data
	value   string        // newest value checked
	users   string
	hour    string
	over    bool
}

// watchResult is what a watch prints when it ends.
type watchResult struct {
	Track        string          `json:"track"`
	VersionCodes []string        `json:"versionCodes"`
	Result       string          `json:"result"`
	Checks       []watchCheck    `json:"checks"`
	Halt         json.RawMessage `json:"halt,omitempty"`
}

type watchCheck struct {
	Metric        string `json:"metric"`
	Limit         string `json:"limit"`
	Value         string `json:"value,omitempty"`
	DistinctUsers string `json:"distinctUsers,omitempty"`
	Hour          string `json:"hour,omitempty"`
	OverLimit     bool   `json:"overLimit"`
}

// Results of a watch.
const (
	watchPassed        = "passed"
	watchLimitExceeded = "limitExceeded"
	watchHalted        = "halted"
	watchHaltValidated = "haltValidated"
)

func newReleasesWatchCmd(a *app) *cobra.Command {
	var (
		track, versionCode string
		crashAbove         string
		anrAbove           string
		minUsers           int
		duration, interval time.Duration
		halt               bool
		confirm, dryRun    bool
	)
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Watch a staged rollout's crash and ANR rates, and halt it if they get too high",
		Long: `Check the crash and ANR rates of a track's staged rollout at intervals,
and stop if a rate goes above its limit. With --halt --confirm, the
release is halted at that point, so it reaches no more users.

Limits are on the user-perceived rates, the ones Play Console's bad
behaviour thresholds use (1.09% for crashes, 0.47% for ANRs overall):

  --crash-rate-above   limit on userPerceivedCrashRate
  --anr-rate-above     limit on userPerceivedAnrRate

Give a limit as the metric's own value (0.0109) or as a percentage
(1.09%). A rate equal to the limit is within it. The watch starts with
the newest hour available for the release's version codes, then checks
each new hour in UTC. It rechecks recent hours for delayed data and
skips hours with fewer users than --min-users.

The watch follows the track's in-progress rollout unless --version-code
selects another release. It stops at the first breach or makes a final
check at --duration, even between regular polls. If the final request
fails, an earlier reading cannot give the watch a pass.

The watch reports these exit codes.

  0   every limit was checked and none was exceeded
  7   a limit was exceeded. Only --halt --confirm applies a halt.
  1   a limit could never be checked: Google Play had no data, or too few
      users, for the whole watch. No data is not a pass.

With --halt, playship rehearses the halt before watching so you find
out about missing permissions early. On a breach, --confirm applies the
halt and --dry-run validates and discards it. Both checks refuse to halt
if the release status or set of version codes has changed. The
no-production policy refuses --halt on production. Without --halt the
command only reads.

Data arrives an hour or more late, and Google Play leaves out hours with
too few users, so a rollout to a small fraction may show nothing for a
while. Run this in CI after "playship publish" or "playship releases
rollout", with a duration that covers the time you want to watch.`,
		Example: `  playship releases watch --track production --crash-rate-above 1.09% --duration 24h

  playship releases watch --track production --crash-rate-above 1% \
      --anr-rate-above 0.47% --min-users 500 --duration 48h --halt --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireTrack(track); err != nil {
				return err
			}
			if cmd.Flags().Changed("version-code") {
				if n, err := strconv.ParseInt(versionCode, 10, 64); err != nil || n < 1 {
					return usagef("--version-code must be a positive integer")
				}
			}
			var limits []*watchLimit
			for _, l := range []struct {
				flag, value, metric string
				set                 play.MetricSet
			}{
				{"crash-rate-above", crashAbove, "userPerceivedCrashRate", play.CrashRate},
				{"anr-rate-above", anrAbove, "userPerceivedAnrRate", play.AnrRate},
			} {
				limit, err := parseLimit(cmd, l.flag, l.value)
				if err != nil {
					return err
				}
				if limit != nil {
					limits = append(limits, &watchLimit{set: l.set, metric: l.metric, given: l.value, limit: limit})
				}
			}
			switch {
			case len(limits) == 0:
				return usagef("give at least one limit: --crash-rate-above or --anr-rate-above")
			case duration <= 0:
				return usagef("--duration must be longer than 0")
			case interval < minWatchInterval:
				return usagef("--interval must be at least %s", minWatchInterval)
			case minUsers < 0:
				return usagef("--min-users cannot be negative")
			case !halt && (confirm || dryRun):
				return usagef("--confirm and --dry-run apply to --halt; without --halt the watch only reads")
			case halt && confirm && dryRun:
				return usagef("--confirm and --dry-run are mutually exclusive")
			case halt && !confirm && !dryRun:
				return usagef("--halt changes your app on Google Play: pass --confirm to halt the release when a limit is exceeded, or --dry-run to have Google Play validate the halt and discard it")
			}
			var haltFlags *editFlags
			if halt {
				if err := a.checkTrackPolicy(track); err != nil {
					return err
				}
				haltFlags = &editFlags{mutating: true, confirm: confirm, dryRun: dryRun}
				if err := a.checkEdit(haltFlags); err != nil {
					return err
				}
			}

			ctx := cmd.Context()
			watched, err := a.watchedRelease(ctx, track, versionCode)
			if err != nil {
				return err
			}
			codes := play.Strings(watched, "versionCodes")
			versions, err := play.VersionClause(codes)
			if err != nil {
				return err
			}
			if halt {
				a.notef("Rehearsing the halt with a dry run before watching.")
				rehearsal := &editFlags{mutating: true, dryRun: true}
				if _, err := a.haltWatchedRelease(ctx, rehearsal, track, versionCode, watched); err != nil {
					return fmt.Errorf("the release could not be halted, so the watch did not start: %w", err)
				}
			}

			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.reportingAPI(ctx)
			if err != nil {
				return err
			}
			result := watchResult{Track: track, VersionCodes: codes}
			breached, err := a.watchLimits(ctx, c, pkg, versions, limits, minUsers, duration, interval)
			if err != nil {
				return err
			}

			var over []string
			for _, l := range limits {
				result.Checks = append(result.Checks, watchCheck{
					Metric: l.metric, Limit: l.given, Value: l.value,
					DistinctUsers: l.users, Hour: l.hour, OverLimit: l.over,
				})
				if l.over {
					over = append(over, fmt.Sprintf("%s %s for %s is above the limit of %s", l.metric, l.value, l.hour, l.given))
				}
			}
			var verdict error
			switch {
			case breached && halt:
				raw, herr := a.haltWatchedRelease(ctx, haltFlags, track, versionCode, watched)
				if herr != nil {
					return fmt.Errorf("%s, and halting the release failed: %w", strings.Join(over, "; "), herr)
				}
				result.Halt = raw
				result.Result = watchHalted
				what := "the release was halted"
				if dryRun {
					result.Result = watchHaltValidated
					what = "dry run: Google Play accepted the halt, and nothing was applied"
				}
				verdict = &thresholdError{msg: strings.Join(over, "; ") + "; " + what}
			case breached:
				result.Result = watchLimitExceeded
				verdict = &thresholdError{msg: strings.Join(over, "; ")}
			default:
				result.Result = watchPassed
				for _, l := range limits {
					if !l.checked {
						verdict = fmt.Errorf("Google Play had no %s for version code %s with enough users during the watch, so the limit of %s was never checked", l.metric, strings.Join(codes, ", "), l.given)
						result.Result = "notChecked"
						break
					}
				}
			}
			raw, err := json.Marshal(result)
			if err != nil {
				return err
			}
			if err := a.print(raw, func(play.Object) *output.TableData { return watchTable(result) }); err != nil {
				return err
			}
			return verdict
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&track, "track", "", "track identifier")
	fl.StringVar(&versionCode, "version-code", "", "watch the release containing this version code (default: the track's in-progress rollout)")
	fl.StringVar(&crashAbove, "crash-rate-above", "", "limit on the user-perceived crash rate, e.g. 1.09% or 0.0109")
	fl.StringVar(&anrAbove, "anr-rate-above", "", "limit on the user-perceived ANR rate, e.g. 0.47% or 0.0047")
	fl.IntVar(&minUsers, "min-users", 0, "ignore an hour with fewer users than this")
	fl.DurationVar(&duration, "duration", 24*time.Hour, "how long to watch, e.g. 6h or 48h")
	fl.DurationVar(&interval, "interval", defaultWatchInterval, "time between checks, at least 10m")
	fl.BoolVar(&halt, "halt", false, "halt the release when a limit is exceeded (needs --confirm or --dry-run)")
	fl.BoolVar(&confirm, "confirm", false, "with --halt, really halt the release")
	fl.BoolVar(&dryRun, "dry-run", false, "with --halt, have Google Play validate the halt and discard it")
	return cmd
}

// watchedRelease reads the release to watch in a temporary edit.
func (a *app) watchedRelease(ctx context.Context, track, versionCode string) (play.Object, error) {
	var rel play.Object
	_, err := a.withEdit(ctx, &editFlags{}, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
		current, err := getTrack(ctx, c, pkg, editID, track)
		if err != nil {
			return nil, err
		}
		rel, err = play.SelectRelease(current, versionCode, play.StatusInProgress)
		if err != nil && versionCode == "" {
			err = fmt.Errorf("%w; to watch a release that is not a staged rollout, select it with --version-code", err)
		}
		return nil, err
	})
	if err != nil {
		return nil, err
	}
	codes := play.Strings(rel, "versionCodes")
	if len(codes) == 0 {
		return nil, fmt.Errorf("the release on track %q has no version codes to watch", track)
	}
	rollout := ""
	if f, ok := play.UserFraction(rel); ok {
		rollout = fmt.Sprintf(" at %s%%", strconv.FormatFloat(f*100, 'f', -1, 64))
	}
	a.notef("Watching release %q on %s (%s, version code %s%s).", play.String(rel, "name"), track, play.String(rel, "status"), strings.Join(codes, ", "), rollout)
	return rel, nil
}

// A new release can retain a watched version code. Repeat the original
// selection and verify all builds and the status inside the edit that
// would halt it. A change to the staged fraction alone is safe.
func (a *app) haltWatchedRelease(ctx context.Context, flags *editFlags, track, versionCode string, watched play.Object) (json.RawMessage, error) {
	return a.editRelease(ctx, flags, track, versionCode, []string{play.StatusInProgress}, func(current play.Object) error {
		want, got := play.Strings(watched, "versionCodes"), play.Strings(current, "versionCodes")
		slices.Sort(want)
		slices.Sort(got)
		before, now := play.String(watched, "status"), play.String(current, "status")
		if before != now || !slices.Equal(want, got) {
			return fmt.Errorf("refusing to halt a changed release on %s. Expected %s with version codes %v, found %s with %v", track, before, want, now, got)
		}
		return play.Halt(current)
	})
}

// watchLimits checks every limit at each interval until one is exceeded or
// the duration ends. It reports whether a limit was exceeded.
func (a *app) watchLimits(ctx context.Context, c *play.Client, pkg, versions string, limits []*watchLimit, minUsers int, duration, interval time.Duration) (bool, error) {
	deadline := a.now().Add(duration)
	failures := 0
	for {
		var pollErr error
		failed := false
		for _, l := range limits {
			rows, err := watchHours(ctx, c, pkg, l, versions)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			// A later page or metric failure must not mask a confirmed breach.
			for _, row := range rows {
				if err := a.checkWatchHour(l, row, minUsers); err != nil {
					return false, err
				}
				if l.over {
					return true, nil
				}
			}
			if err != nil {
				pollErr = fmt.Errorf("checking %s: %w", l.metric, err)
				var apiErr *play.APIError
				switch {
				case errors.As(err, &apiErr) && apiErr.QuotaExceeded():
					a.notef("Google Play's limit on vitals queries was reached.")
				case errors.As(err, &apiErr) && (apiErr.PermissionDenied() || apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusBadRequest):
					// Wrong setup will not fix itself.
					return false, err
				default:
					failed = true
					a.notef("Checking %s failed (%v).", l.metric, err)
				}
				continue
			}
			if len(rows) == 0 {
				a.notef("%s: no hourly data for this release yet.", l.metric)
			}
		}
		if failed {
			failures++
			if failures >= maxWaitFailures {
				return false, fmt.Errorf("giving up after %d failed checks in a row", failures)
			}
		} else {
			failures = 0
		}
		remaining := deadline.Sub(a.now())
		if remaining <= 0 {
			// An earlier reading cannot certify a failed final check.
			return false, pollErr
		}
		// Check at the deadline even when it falls between regular polls.
		if err := a.sleep(ctx, min(interval, remaining)); err != nil {
			return false, err
		}
	}
}

func (a *app) checkWatchHour(l *watchLimit, row play.MetricsRow, minUsers int) error {
	value, _ := row.Metric(l.metric)
	users, _ := row.Metric("distinctUsers")
	hour := row.StartTime.String()
	if minUsers > 0 {
		if n, ok := metricNumber(users); !ok || n.Cmp(big.NewRat(int64(minUsers), 1)) < 0 {
			a.notef("%s %s for %s: %s users, fewer than --min-users %d; not counted.", l.metric, value, hour, orNone(users), minUsers)
			return nil
		}
	}
	v, ok := metricNumber(value)
	if !ok {
		return fmt.Errorf("Google Play sent %s = %q, which is not a finite number", l.metric, value)
	}
	over := v.Cmp(l.limit) > 0
	if !over && hour < l.hour {
		return nil // keep the latest eligible reading in the summary
	}
	l.checked, l.value, l.users, l.hour, l.over = true, value, users, hour, over
	a.notef("%s %s for %s (%s users); limit %s.", l.metric, value, hour, orNone(users), l.given)
	return nil
}

// Start with the newest hour. After that, cover every intervening hour
// even when Google Play publishes several hours of data in one batch.
func watchHours(ctx context.Context, c *play.Client, pkg string, l *watchLimit, versions string) ([]play.MetricsRow, error) {
	resource := play.ReportingAppPath(pkg, l.set.Resource)
	info, err := c.Do(ctx, http.MethodGet, resource, nil, nil)
	if err != nil {
		return nil, err
	}
	freshness, ok, err := play.Freshness(info, play.PeriodHourly)
	if err != nil || !ok {
		return nil, err
	}
	spec, _, err := play.Window{Hourly: true, Points: watchLookbackHours}.Timeline(freshness)
	if err != nil {
		return nil, err
	}
	if !l.lastEnd.IsZero() && l.lastEnd.String() < spec.StartTime.String() {
		spec.StartTime = l.lastEnd
	}
	rows, err := queryMetricRows[play.MetricsRow](ctx, c, resource+":query", play.MetricsQuery{
		TimelineSpec: spec,
		Metrics:      []string{l.metric, "distinctUsers"},
		Filter:       versions,
	})
	if err != nil && l.lastEnd.IsZero() {
		// A partial response cannot tell us which hour is the newest.
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(r play.MetricsRow) bool {
		_, ok := r.Metric(l.metric)
		return !ok
	})
	if len(rows) == 0 {
		// Keep the first empty check as the starting point until data
		// arrives. A later empty check must not move it forward.
		if err == nil && l.lastEnd.IsZero() {
			l.lastEnd = spec.EndTime
		}
		return nil, err
	}
	slices.SortFunc(rows, func(a, b play.MetricsRow) int {
		return strings.Compare(a.StartTime.String(), b.StartTime.String())
	})
	since := l.since
	if l.lastEnd.IsZero() {
		since = rows[len(rows)-1].StartTime.String()
	} else if since == "" {
		// Include all hours since the first empty check. Only a
		// complete response can also establish an earlier baseline.
		since = l.lastEnd.String()
		if err == nil {
			since = min(since, rows[len(rows)-1].StartTime.String())
		}
	}
	if err == nil {
		l.since, l.lastEnd = since, spec.EndTime
	}
	// Recheck recent hours. Google may fill a gap or revise a sample
	// above --min-users after publishing a newer hour.
	for len(rows) > 0 && rows[0].StartTime.String() < since {
		rows = rows[1:]
	}
	return rows, err
}

func orNone(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func watchTable(r watchResult) *output.TableData {
	t := &output.TableData{Headers: []string{"TRACK", "VERSION CODES", "METRIC", "LIMIT", "NEWEST", "USERS", "HOUR (UTC)", "RESULT"}}
	for _, c := range r.Checks {
		verdict := "within limit"
		switch {
		case c.OverLimit:
			verdict = "over limit"
		case c.Value == "":
			verdict = "not checked"
		}
		t.Rows = append(t.Rows, []string{r.Track, strings.Join(r.VersionCodes, ", "), c.Metric, c.Limit, c.Value, c.DistinctUsers, c.Hour, verdict})
	}
	return t
}
