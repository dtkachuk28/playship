package cli

import (
	"strings"
	"testing"
)

func TestListPaginationRejectsTokenCycles(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		route string
		param string
	}{
		{[]string{"reviews", "list"}, "GET " + appPrefix + "/reviews", "token"},
		{[]string{"purchases", "voided"}, "GET " + purchasesRoute + "/voidedpurchases", "token"},
		{[]string{"subscriptions", "list"}, "GET " + appPrefix + "/subscriptions", "pageToken"},
		{[]string{"reports", "list", "--bucket", testBucket}, bucketRoute, "pageToken"},
	} {
		t.Run(strings.Join(tc.args[:2], " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			for _, token := range []string{"first-token", "second-token", "first-token"} {
				page := `{"nextPageToken":"` + token + `"}`
				if tc.param == "token" {
					page = `{"tokenPagination":` + page + `}`
				}
				f.then(tc.route, 200, page)
			}
			f.on(tc.route, 400, `{}`) // bound a regression that follows the cycle
			res := run(t, srv, append(tc.args, "--paginate")...)
			if res.code != ExitError || res.stdout != "" || !strings.Contains(res.stderr, "repeated page token") || strings.Contains(res.stderr, "first-token") {
				t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
			}
			f.assertCalls(tc.route, tc.route+"?"+tc.param+"=first-token", tc.route+"?"+tc.param+"=second-token")
		})
	}
}

func TestReviewsPaginationIncludesStartingToken(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + appPrefix + "/reviews"
	f.then(route, 200, `{"tokenPagination":{"nextPageToken":"start"}}`)
	f.on(route, 400, `{}`)
	res := run(t, srv, "reviews", "list", "--token", "start", "--paginate")
	if res.code != ExitError || res.stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls(route + "?token=start")
}

func TestPaginationRejectsMalformedContinuation(t *testing.T) {
	for _, reply := range []string{`{"nextPageToken":42}`, `{"nextPageToken":null}`, `{"error":{"code":502}}`, `null`, ""} {
		f, srv := newFakePlay(t)
		route := "GET " + appPrefix + "/subscriptions"
		f.on(route, 200, `{"subscriptions":[{"productId":"a"}],"nextPageToken":"p2"}`)
		f.on(route+"?pageToken=p2", 200, reply)
		res := run(t, srv, "subscriptions", "list", "--paginate")
		if res.code != ExitError || res.stdout != "" {
			t.Fatalf("second page %s produced a partial result: %+v", reply, res)
		}
		f.assertCalls(route, route+"?pageToken=p2")
	}
}

// A first page with no body is an empty list: Google Play sends 204 No
// Content for an app with no one-time products.
func TestPaginationAcceptsAFirstPageWithNoBody(t *testing.T) {
	for _, status := range []int{204, 200} {
		f, srv := newFakePlay(t)
		route := "GET " + appPrefix + "/oneTimeProducts"
		f.on(route, status, ``)
		res := run(t, srv, "products", "list", "--paginate")
		if res.code != ExitOK || res.stdout != `{"oneTimeProducts":[]}`+"\n" {
			t.Fatalf("status %d: %+v", status, res)
		}
		if res := run(t, srv, "products", "list", "-o", "table"); res.code != ExitOK {
			t.Fatalf("status %d, one page: %+v", status, res)
		}
		f.assertCalls(route, route)
	}
}

func TestReviewsPaginationRejectsInvalidTokenContainer(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + appPrefix + "/reviews"
	f.on(route, 200, `{"reviews":[{"reviewId":"a"}],"tokenPagination":null}`)
	res := run(t, srv, "reviews", "list", "--paginate")
	if res.code != ExitError || res.stdout != "" {
		t.Fatalf("malformed tokenPagination produced a partial result: %+v", res)
	}
	f.assertCalls(route)
}
