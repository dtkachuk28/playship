package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
	// watchLookbackHours is how far back each check looks for the newest
	// hour with data. Google Play leaves out hours with too few users, so
	// the newest hour it has may not be the last one.
	watchLookbackHours = 6
)

// watchLimit is one rate limit a watch checks, with what the checks found.
type watchLimit struct {
	flag   string
	set    play.MetricSet
	metric string
	given  string
	limit  float64

	checked bool   // at least one check had enough data
	value   string // newest value checked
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
and stop if a rate goes above its limit. With --halt, the release is
halted at that point, so it reaches no more users.

Limits are on the user-perceived rates, the ones Play Console's bad
behaviour thresholds use (1.09% for crashes, 0.47% for ANRs overall):

  --crash-rate-above   limit on userPerceivedCrashRate
  --anr-rate-above     limit on userPerceivedAnrRate

Give a limit as the metric's own value (0.0109) or with a percent sign
(1.09%). Each check reads hourly data, in UTC, for the release's version
codes only, and compares the newest hour Google Play has. --min-users skips
an hour with fewer users than that, because one crash among ten users is
a 10% crash rate.

The release watched is the track's in-progress rollout unless
--version-code selects another. The watch ends after --duration. Exit
codes:

  0   every limit was checked and none was exceeded
  7   a limit was exceeded (and, with --halt, the release was halted)
  1   a limit could never be checked: Google Play had no data, or too few
      users, for the whole watch. No data is not a pass.

Halting changes your app on Google Play, so --halt needs --confirm, or
--dry-run to have Google Play validate the halt and discard it. Before
the watch starts, the halt is rehearsed as a dry run, so a missing
permission or a release that cannot be halted shows up at once and not
hours later. The policy of the profile applies: under no-production,
--halt is refused for the production track. Without --halt the command
only reads.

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
			var limits []*watchLimit
			for _, l := range []struct {
				flag, value, metric string
				set                 play.MetricSet
			}{
				{"crash-rate-above", crashAbove, "userPerceivedCrashRate", play.CrashRate},
				{"anr-rate-above", anrAbove, "userPerceivedAnrRate", play.AnrRate},
			} {
				limit, ok, err := parseLimit(l.flag, l.value)
				if err != nil {
					return err
				}
				if ok {
					limits = append(limits, &watchLimit{flag: l.flag, set: l.set, metric: l.metric, given: l.value, limit: limit})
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
				if confirm {
					if err := a.requireApply("halting a release"); err != nil {
						return err
					}
				}
				haltFlags = &editFlags{mutating: true, confirm: confirm, dryRun: dryRun}
			}

			ctx := cmd.Context()
			codes, err := a.watchedRelease(ctx, track, versionCode)
			if err != nil {
				return err
			}
			if halt {
				a.notef("Rehearsing the halt with a dry run before watching.")
				rehearsal := &editFlags{mutating: true, dryRun: true}
				if _, err := a.editRelease(ctx, rehearsal, track, codes[0], nil, play.Halt); err != nil {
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
			versions, err := play.VersionClause(codes)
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
				raw, herr := a.editRelease(ctx, haltFlags, track, codes[0], nil, play.Halt)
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

// watchedRelease reads the track in a temporary edit and returns the version
// codes of the release to watch.
func (a *app) watchedRelease(ctx context.Context, track, versionCode string) ([]string, error) {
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
	return codes, nil
}

// watchLimits checks every limit at each interval until one is exceeded or
// the duration ends. It reports whether a limit was exceeded.
func (a *app) watchLimits(ctx context.Context, c *play.Client, pkg, versions string, limits []*watchLimit, minUsers int, duration, interval time.Duration) (bool, error) {
	var elapsed time.Duration
	failures := 0
	for {
		failed := false
		for _, l := range limits {
			row, err := latestHour(ctx, c, pkg, l, versions)
			if err != nil {
				var apiErr *play.APIError
				switch {
				case ctx.Err() != nil:
					return false, ctx.Err()
				case errors.As(err, &apiErr) && apiErr.QuotaExceeded():
					a.notef("Google Play's limit on vitals queries was reached; checking again later.")
				case errors.As(err, &apiErr) && (apiErr.PermissionDenied() || apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusBadRequest):
					// Wrong setup will not fix itself.
					return false, err
				default:
					failed = true
					a.notef("Checking %s failed (%v).", l.metric, err)
				}
				continue
			}
			if row == nil {
				a.notef("%s: no hourly data for this release yet.", l.metric)
				continue
			}
			value, _ := row.Metric(l.metric)
			users, _ := row.Metric("distinctUsers")
			hour := row.StartTime.String()
			if minUsers > 0 {
				if n, err := strconv.ParseFloat(users, 64); err != nil || n < float64(minUsers) {
					a.notef("%s %s for %s: %s users, fewer than --min-users %d; not counted.", l.metric, value, hour, orNone(users), minUsers)
					continue
				}
			}
			v, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return false, fmt.Errorf("Google Play sent %s = %q, which is not a number", l.metric, value)
			}
			l.checked, l.value, l.users, l.hour, l.over = true, value, users, hour, v > l.limit
			a.notef("%s %s for %s (%s users); limit %s.", l.metric, value, hour, orNone(users), l.given)
		}
		for _, l := range limits {
			if l.over {
				return true, nil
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
		if elapsed+interval > duration {
			return false, nil
		}
		if err := a.sleep(ctx, interval); err != nil {
			return false, err
		}
		elapsed += interval
	}
}

// latestHour returns the newest hourly row with the limit's metric for the
// version codes, or nil if Google Play has none.
func latestHour(ctx context.Context, c *play.Client, pkg string, l *watchLimit, versions string) (*play.MetricsRow, error) {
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
	raw, err := c.Do(ctx, http.MethodPost, resource+":query", nil, play.MetricsQuery{
		TimelineSpec: spec,
		Metrics:      []string{l.metric, "distinctUsers"},
		Filter:       versions,
	})
	if err != nil {
		return nil, err
	}
	rows, err := play.DecodeMetricsRows(raw)
	if err != nil {
		return nil, err
	}
	var newest *play.MetricsRow
	for i := range rows {
		if _, ok := rows[i].Metric(l.metric); ok && (newest == nil || rows[i].StartTime.String() > newest.StartTime.String()) {
			newest = &rows[i]
		}
	}
	return newest, nil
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
