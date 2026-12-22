// Command apimethods compares the methods Google documents for its Play
// APIs with the list in methods.txt, so that a method or a parameter that
// Google adds, changes or removes is noticed.
//
//	go run ./internal/tools/apimethods internal/tools/apimethods/methods.txt
//	go run ./internal/tools/apimethods -update internal/tools/apimethods/methods.txt
//
// It reads Google's public discovery documents and needs no credentials.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

var documents = []string{
	"https://androidpublisher.googleapis.com/$discovery/rest?version=v3",
	"https://playdeveloperreporting.googleapis.com/$discovery/rest?version=v1beta1",
}

func main() {
	update := flag.Bool("update", false, "write the current methods to the file")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: apimethods [-update] <file>")
		os.Exit(2)
	}
	if err := run(os.Stdout, documents, flag.Arg(0), *update); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(out io.Writer, urls []string, file string, update bool) error {
	var current []string
	for _, url := range urls {
		methods, err := fetch(url)
		if err != nil {
			return fmt.Errorf("%s: %w", url, err)
		}
		current = append(current, methods...)
	}
	slices.Sort(current)
	if update {
		return os.WriteFile(file, []byte(strings.Join(current, "\n")+"\n"), 0o644)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	known := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")), "\n")
	added, removed := missing(current, known), missing(known, current)
	if len(added)+len(removed) == 0 {
		fmt.Fprintf(out, "No changes in %d methods.\n", len(current))
		return nil
	}
	for _, line := range removed {
		fmt.Fprintln(out, "-", line)
	}
	for _, line := range added {
		fmt.Fprintln(out, "+", line)
	}
	return fmt.Errorf("Google's API methods changed: decide whether playship should follow, then run `make api-methods` and commit the result")
}

// missing returns the lines of a that are not in b.
func missing(a, b []string) []string {
	var out []string
	for _, line := range a {
		if !slices.Contains(b, line) {
			out = append(out, line)
		}
	}
	return out
}

func fetch(url string) ([]string, error) {
	client := &http.Client{Timeout: time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return methods(resp.Body)
}

type resource struct {
	Methods map[string]struct {
		ID         string `json:"id"`
		HTTPMethod string `json:"httpMethod"`
		Path       string `json:"path"`
		FlatPath   string `json:"flatPath"`
		Parameters map[string]struct {
			Location string `json:"location"`
		} `json:"parameters"`
	} `json:"methods"`
	Resources map[string]resource `json:"resources"`
}

// methods lists a discovery document's methods, one line each: the ID, the
// HTTP method, the path and the query parameters.
func methods(r io.Reader) ([]string, error) {
	var doc resource
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return nil, err
	}
	var lines []string
	var walk func(resource)
	walk = func(r resource) {
		for _, m := range r.Methods {
			path := m.FlatPath
			if path == "" {
				path = m.Path
			}
			fields := []string{m.ID, m.HTTPMethod, path}
			var query []string
			for name, p := range m.Parameters {
				if p.Location == "query" {
					query = append(query, name)
				}
			}
			if len(query) > 0 {
				slices.Sort(query)
				fields = append(fields, "?"+strings.Join(query, ","))
			}
			lines = append(lines, strings.Join(fields, " "))
		}
		for _, sub := range r.Resources {
			walk(sub)
		}
	}
	walk(doc)
	if len(lines) == 0 {
		return nil, fmt.Errorf("the document lists no methods")
	}
	slices.Sort(lines)
	return lines, nil
}
