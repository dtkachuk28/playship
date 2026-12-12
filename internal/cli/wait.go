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
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// timeoutError marks a wait that ran out of time (exit code 5).
type timeoutError struct{ msg string }

func (e *timeoutError) Error() string { return e.msg }

const (
	// Listing a track's releases has a small quota of its own, shared by
	// every track of the app and not in Google's published limits: checks
	// about a minute apart use it up within the hour. So the default is to
	// check every five minutes, and never more often than once a minute.
	defaultWaitInterval = 5 * time.Minute
	minWaitInterval     = time.Minute
	// maxWaitBackoff caps our own backoff, never a server's Retry-After.
	maxWaitBackoff = 15 * time.Minute
	// maxWaitFailures is how many checks in a row may fail before a wait
	// gives up; one bad response should not end an hours-long wait.
	maxWaitFailures = 5
)

func newReleasesWaitCmd(a *app) *cobra.Command {
	var track, versionCode, until string
	var timeout, interval time.Duration
	cmd := &cobra.Command{
		Use:   "wait",
		Short: "Wait until a release is approved or published",
		Long: `Check a release's review state repeatedly until it reaches the target,
then print it.

  --until published   wait until the release is available to users (default)
  --until approved    wait until review has passed, published or not

The release with the highest version code on the track is watched unless
--version-code selects another. The command exits as soon as waiting can
no longer help: when the release is rejected, is still a draft, or has not
been sent for review.

Exit codes: 0 when the target is reached, 5 when --timeout runs out first,
1 when the release cannot get there by waiting.

This reads live state without opening an edit, so it never disturbs other
work. Review can take hours or days; set --timeout to suit your CI job.
The timeout includes token requests, Play requests, retries and pauses.
No new poll starts at the deadline. Some local credential helpers, such
as the system keychain, can take longer to return. Exit 5 means the
target was not confirmed in time. Use "playship releases status" to
check the current state.

Google Play allows only a small number of release listings in a short
time, shared by every track of the app, so checks are five minutes apart
by default. Each check makes one listing request. After a quota error
the interval doubles up to 15 minutes, unless already longer. A longer
Retry-After from Google Play takes precedence. A successful check resets
the interval. The timeout still applies during these pauses.`,
		Example: `  playship publish --aab app.aab --track production --confirm
  playship releases wait --track production --timeout 2h

  playship releases wait --track production --version-code 42 --until approved`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkVersionSelector(cmd, versionCode); err != nil {
				return err
			}
			if !contains(play.WaitTargets, until) {
				return usagef("--until must be one of: %s", strings.Join(play.WaitTargets, ", "))
			}
			if interval < minWaitInterval {
				return usagef("--interval must be at least %s", minWaitInterval)
			}
			if timeout < 0 {
				return usagef("--timeout cannot be negative; use 0 to wait without a limit")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if timeout > 0 {
				describe := "the latest release"
				if versionCode != "" {
					describe = "version code " + versionCode
				}
				expired := &timeoutError{msg: fmt.Sprintf("timed out after %s waiting for %s on %s to be %s", timeout, describe, track, until)}
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeoutCause(ctx, timeout, expired)
				defer cancel()
			}
			raw, err := a.waitForRelease(ctx, pkg, track, versionCode, until, interval)
			// The wait's own deadline is exit 5. A caller cancelling the
			// command or a single request timing out is a different event.
			if cause := waitDeadline(ctx, 0); cause != nil {
				return cause
			}
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				return summaryTable([]play.Object{obj})
			})
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&track, "track", "production", "track identifier")
	fl.StringVar(&versionCode, "version-code", "", "watch the release containing this version code (default: the highest on the track)")
	fl.StringVar(&until, "until", play.UntilPublished, "state to wait for: published or approved")
	fl.DurationVar(&timeout, "timeout", time.Hour, "give up after this long, e.g. 30m or 2h; 0 waits without a limit")
	fl.DurationVar(&interval, "interval", defaultWaitInterval, "time between checks, at least 1m")
	return cmd
}

// releaseSummaries splits a tracks.releases.list response into its
// releases, keeping each one's JSON exactly as the API sent it.
func releaseSummaries(raw []byte, track string) ([]json.RawMessage, []play.Object, error) {
	if !utf8.Valid(raw) {
		return nil, nil, fmt.Errorf("invalid UTF-8 in releases response")
	}
	releases, page, err := decodeList[json.RawMessage](nonEmpty(raw), "releases")
	if err != nil {
		return nil, nil, err
	}
	if len(page) > 0 && releases == nil {
		return nil, nil, fmt.Errorf("missing releases in API response")
	}
	decoded := make([]play.Object, len(releases))
	for i, rel := range releases {
		obj, err := play.DecodeObject(rel)
		if err != nil || !validReleaseSummary(obj, track) {
			return nil, nil, fmt.Errorf("invalid release summary at index %d for track %q", i, track)
		}
		decoded[i] = obj
	}
	return releases, decoded, nil
}

// Silently dropping a malformed artifact could make an older, published
// release appear to be the latest. Allow future lifecycle states.
func validReleaseSummary(obj play.Object, track string) bool {
	state, _ := obj["releaseLifecycleState"].(string)
	if _, failed := obj["error"]; failed || strings.TrimSpace(state) == "" {
		return false
	}
	if name, present := obj["releaseName"]; present {
		if _, ok := name.(string); !ok {
			return false
		}
	}
	if actual, ok := obj["track"]; ok && actual != track {
		return false
	}
	if raw, present := obj["activeArtifacts"]; present {
		artifacts, ok := raw.([]any)
		if !ok {
			return false
		}
		for _, item := range artifacts {
			artifact, _ := item.(play.Object)
			code := play.String(artifact, "versionCode")
			n, err := strconv.ParseInt(code, 10, 32)
			if err != nil || n < 1 || strconv.FormatInt(n, 10) != code {
				return false
			}
		}
	}
	return true
}

// waitDeadline returns the cancellation cause if the wait has ended. If
// the next poll would fall on or after the deadline, wait only for that
// deadline or an earlier cancellation. A zero pause also handles a result
// arriving at expiry before the context timer has run.
func waitDeadline(ctx context.Context, pause time.Duration) error {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= pause {
		<-ctx.Done()
	}
	return context.Cause(ctx)
}

// waitForRelease polls tracks.releases.list until the selected release
// reaches the target, is blocked, or the timeout passes. It returns the
// release summary as the API sent it.
func (a *app) waitForRelease(ctx context.Context, pkg, track, versionCode, until string, interval time.Duration) (json.RawMessage, error) {
	c, err := a.api(ctx)
	if err != nil {
		return nil, err
	}
	var (
		failures  int
		lastState string
		backoff   = interval
	)
	for {
		if err := waitDeadline(ctx, 0); err != nil {
			return nil, err
		}
		raw, err := c.ListReleases(ctx, pkg, track)
		var apiErr *play.APIError
		pause := backoff
		if errors.As(err, &apiErr) {
			pause = max(pause, apiErr.RetryAfter)
		}
		switch {
		case err == nil:
			failures, backoff, pause = 0, interval, interval
			raws, summaries, derr := releaseSummaries(raw, track)
			if derr != nil {
				return nil, derr
			}
			if i := play.SelectSummaryIndex(summaries, versionCode); i >= 0 {
				summary := summaries[i]
				state := play.String(summary, "releaseLifecycleState")
				done, werr := play.WaitDecision(state, until)
				if werr != nil {
					return nil, fmt.Errorf("release %q on %s is %s: %w", play.String(summary, "releaseName"), track, play.ShortLifecycle(state), werr)
				}
				if done {
					return raws[i], nil
				}
				if state != lastState {
					a.notef("Release %q on %s is %s; waiting for it to be %s.", play.String(summary, "releaseName"), track, play.ShortLifecycle(state), until)
					lastState = state
				}
			} else if lastState != "absent" {
				if versionCode != "" {
					a.notef("No release with version code %s on %s yet; waiting.", versionCode, track)
				} else {
					a.notef("%s. Waiting.", emptyReleaseListNote(track))
				}
				lastState = "absent"
			}
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case apiErr != nil && apiErr.QuotaExceeded():
			// The limit on listing releases says nothing about the release,
			// so it is not a failure: check less often and keep waiting.
			if backoff < maxWaitBackoff {
				backoff = min(backoff*2, maxWaitBackoff)
			}
			pause = max(pause, backoff)
			a.notef("Google Play's limit on listing releases was reached. Next check in %s if time permits.", pause)
		default:
			// Wrong package, track or permissions will not fix themselves.
			if apiErr != nil && (apiErr.PermissionDenied() || apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusBadRequest) {
				return nil, err
			}
			failures++
			if failures >= maxWaitFailures {
				return nil, fmt.Errorf("giving up after %d failed checks in a row: %w", failures, err)
			}
			a.notef("Check failed (%v); trying again in %s.", err, pause)
		}

		if err := waitDeadline(ctx, pause); err != nil {
			return nil, err
		}
		if err := a.sleep(ctx, pause); err != nil {
			return nil, err
		}
	}
}

// sleep waits for d, or returns early when ctx is cancelled.
func (a *app) sleep(ctx context.Context, d time.Duration) error {
	if a.Sleep != nil {
		return a.Sleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// summaryTable renders release summaries from tracks.releases.list.
func summaryTable(summaries []play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"TRACK", "RELEASE", "STATE", "VERSION CODES"}}
	for _, rel := range summaries {
		t.Rows = append(t.Rows, []string{
			play.String(rel, "track"),
			play.String(rel, "releaseName"),
			play.ShortLifecycle(play.String(rel, "releaseLifecycleState")),
			strings.Join(play.SummaryVersionCodes(rel), ", "),
		})
	}
	return t
}
