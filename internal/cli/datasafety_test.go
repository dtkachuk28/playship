package cli

import (
	"strings"
	"testing"
)

func TestDataSafetyUpdate(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + appPrefix + "/dataSafety"
	f.on(route, 200, `{}`)
	csv := "Question ID (machine readable),Response ID (machine readable),Response value,Answer requirement,Human-friendly question label\nPSL_DATA_COLLECTION_COLLECTS_PERSONAL_DATA,,true,REQUIRED,\"Does your app collect, \"\"or\"\" share?\"\n"
	file := writeFile(t, "data_safety.csv", "\xef\xbb\xbf"+csv)

	res := run(t, srv, "data-safety", "update", "--file", file, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route)
	// The CSV is sent as one JSON string, without the byte order mark.
	f.assertBody(route, `{"safetyLabels":"Question ID (machine readable),Response ID (machine readable),Response value,Answer requirement,Human-friendly question label\nPSL_DATA_COLLECTION_COLLECTS_PERSONAL_DATA,,true,REQUIRED,\"Does your app collect, \"\"or\"\" share?\"\n"}`)

	res = runStreams(t, srv, testPkg, Streams{In: strings.NewReader(csv)}, "data-safety", "update", "--file", "-", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("stdin: exit %d: %s", res.code, res.stderr)
	}
}

func TestDataSafetyUsageErrorsMakeNoRequests(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no file":    {[]string{"data-safety", "update", "--confirm"}, "--file is required"},
		"empty":      {[]string{"data-safety", "update", "--file", writeFile(t, "e.csv", " \n"), "--confirm"}, "is empty"},
		"not utf-8":  {[]string{"data-safety", "update", "--file", writeFile(t, "b.csv", "a,\xff\xfe\n"), "--confirm"}, "not UTF-8"},
		"no confirm": {[]string{"data-safety", "update", "--file", writeFile(t, "ok.csv", "a,b\n")}, "pass --confirm"},
		"missing":    {[]string{"data-safety", "update", "--file", "/nonexistent/x.csv", "--confirm"}, "cannot read --file"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tc.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tc.want)
			}
			f.assertCalls()
		})
	}
}
