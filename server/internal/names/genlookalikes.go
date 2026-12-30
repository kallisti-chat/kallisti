//go:build ignore

// Makes lookalikes.txt from Unicode's confusables.txt (UTS #39), of the
// Unicode version of Go's own tables: go run genlookalikes.go
package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"unicode"
)

func fetch(url string) string {
	res, err := http.Get(url)
	if err != nil {
		log.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		log.Fatal(url, ": ", res.Status, " ", err)
	}
	return strings.TrimPrefix(string(b), "\ufeff")
}

func main() {
	url := "https://www.unicode.org/Public/" + unicode.Version + "/security/confusables.txt"
	from := map[string][]string{} // what characters look like: the characters
	for line := range strings.Lines(fetch(url)) {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Split(line, ";")
		if len(f) != 3 {
			continue
		}
		to := strings.Join(strings.Fields(f[1]), " ")
		from[to] = append(from[to], strings.TrimSpace(f[0]))
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "# Characters that look alike, from %s\n# (genlookalikes.go). Each line: what they look like; the characters.\n#\n", url)
	for line := range strings.Lines(strings.TrimSpace(fetch("https://www.unicode.org/license.txt"))) {
		out.WriteString(strings.TrimRight("# "+line, " \r\n") + "\n")
	}
	targets := make([]string, 0, len(from))
	for to := range from {
		targets = append(targets, to)
	}
	slices.Sort(targets)
	for _, to := range targets {
		fmt.Fprintf(&out, "%s;%s\n", to, strings.Join(from[to], " "))
	}
	if err := os.WriteFile("lookalikes.txt", out.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}
