package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/osama-salman99/vps-health/site"
)

// pagePolicy is what a page here may load and run, told to the browser with every page
// (Content-Security-Policy). Only the scripts written in Health's own pages, each named by its fingerprint,
// Health's own files and the shared scripts on the bare domain run. Text that somehow got into a page (an app's
// name, a log line) is shown, never run.
//
// Every page names the scripts of all of them: a tab switch puts the next page into the one already open, which
// keeps the policy it came with. spa.js runs a page's body scripts wrapped in a function, so those are named in
// both forms.
var pagePolicy = sync.OnceValue(func() string {
	prints := map[string]bool{}
	names, _ := fs.Glob(staticFS, "static/*.html")
	for _, name := range names {
		page, err := staticFS.ReadFile(name)
		if err != nil {
			continue
		}
		for _, script := range inlineScripts(page) {
			prints[fingerprint(script)] = true
			prints[fingerprint("(function(){\n"+script+"\n})();")] = true
		}
	}
	all := make([]string, 0, len(prints))
	for p := range prints {
		all = append(all, p)
	}
	sort.Strings(all)
	root := site.URL("", "")
	return "default-src 'none'; script-src 'self' " + root + " " + strings.Join(all, " ") +
		"; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data: blob: " + root +
		"; connect-src 'self' " + root + "; manifest-src 'self'; worker-src 'self'; form-action 'self' " + root +
		" https://*." + site.Domain() + "; base-uri 'none'; frame-ancestors 'self' " + root
})

func setPagePolicy(w http.ResponseWriter) { w.Header().Set("Content-Security-Policy", pagePolicy()) }

// A comment (which may speak of scripts), or a script with what stands in it.
var scriptTag = regexp.MustCompile(`(?is)<!--.*?-->|<script\b([^>]*)>(.*?)</script\s*>`)
var scriptFile = regexp.MustCompile(`(?i)(^|\s)src\s*=`)

func inlineScripts(page []byte) []string {
	var out []string
	for _, m := range scriptTag.FindAllSubmatch(bytes.ReplaceAll(page, []byte("\r\n"), []byte("\n")), -1) {
		if len(m[2]) > 0 && !scriptFile.Match(m[1]) {
			out = append(out, string(m[2]))
		}
	}
	return out
}

func fingerprint(script string) string {
	sum := sha256.Sum256([]byte(script))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}
