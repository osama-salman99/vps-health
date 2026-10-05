package deployer

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// A push travels build → release → deploy before it is live, and only the last
// leg happens on this VPS. The first two run on GitHub Actions, which sends us
// nothing until the release is out, so this file asks GitHub how each service's
// newest build is doing and joins that to what the deployer knows, giving the
// Overview one line per push from the moment it lands until it is live.

// Pipeline is one push on its way to being live, as the Overview shows it.
type Pipeline struct {
	Name  string `json:"name"`
	SHA   string `json:"sha"`   // short commit id
	Title string `json:"title"` // first line of the commit message
	URL   string `json:"url"`   // the build on GitHub
	// Stage is queued / building / releasing / waiting (released, deploy not
	// started) / deploying / live / build_failed / deploy_failed.
	Stage       string `json:"stage"`
	Step        string `json:"step,omitempty"`         // the build step running now
	Tag         string `json:"tag,omitempty"`          // the release, once it exists
	Started     int64  `json:"started"`                // when the build started
	BuiltAt     int64  `json:"built_at,omitempty"`     // when the build (and so the release) finished
	DeploySince int64  `json:"deploy_since,omitempty"` // when the deploy started
	LiveAt      int64  `json:"live_at,omitempty"`
	// How long this service usually takes, so the page can draw progress: the
	// median of its recent builds, and its last deploy from release to live.
	TypicalBuildSec  float64 `json:"typical_build_sec"`
	TypicalDeploySec float64 `json:"typical_deploy_sec"`
	Retrying         bool    `json:"retrying,omitempty"` // a failed deploy that will be tried again
}

// GitHub tells us about pushes and builds through the webhook (NudgeBuilds), so
// polling is only the fallback: every minute when nothing is building, and every
// 10 s while something is, because the step a build is on only comes from asking.
// The requests carry an ETag, and GitHub does not count an unchanged (304) answer
// against the rate limit, so either costs next to nothing.
const (
	pipelineInterval = 10 * time.Second
	idleInterval     = time.Minute
)

// How long a finished push stays on the page: long enough to see it land, short
// enough that the strip is empty on an ordinary day.
const (
	showLiveFor   = 10 * time.Minute
	showFailedFor = 2 * time.Hour
)

type ghRun struct {
	ID         int64  `json:"id"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`     // queued / in_progress / completed
	Conclusion string `json:"conclusion"` // success / failure / cancelled / …
	HTMLURL    string `json:"html_url"`
	StartedAt  string `json:"run_started_at"`
	UpdatedAt  string `json:"updated_at"`
	HeadCommit struct {
		Message string `json:"message"`
	} `json:"head_commit"`
}

type repoBuilds struct {
	etag string
	runs []ghRun // newest first
	step string  // the running step of runs[0], while it runs
	// lastDeploySec is how long the newest live release took from published to
	// live — the best guess for how long the next deploy will take.
	lastDeploySec float64
}

var (
	buildsMu sync.Mutex
	builds   = map[string]*repoBuilds{} // repo -> what GitHub last said
)

var nudges = make(chan string, 32)

// NudgeBuilds asks for a repo's builds right away, because GitHub just said
// something about them changed. It never blocks the webhook.
func NudgeBuilds(repo string) {
	select {
	case nudges <- repo:
	default:
	}
}

// PollBuilds keeps the build cache fresh for every enabled service.
func PollBuilds() {
	refreshAll := func() {
		for _, s := range Get().Services {
			if s.Enabled {
				refreshBuilds(s.Repo)
			}
		}
	}
	refreshAll()
	last := time.Now()
	tick := time.NewTicker(pipelineInterval)
	for {
		select {
		case repo := <-nudges:
			refreshBuilds(repo)
		case <-tick.C:
			if anyBuilding() || time.Since(last) >= idleInterval {
				refreshAll()
				last = time.Now()
			}
		}
	}
}

func anyBuilding() bool {
	buildsMu.Lock()
	defer buildsMu.Unlock()
	for _, rb := range builds {
		if len(rb.runs) > 0 && rb.runs[0].Status != "completed" {
			return true
		}
	}
	return false
}

func refreshBuilds(repo string) {
	buildsMu.Lock()
	rb := builds[repo]
	if rb == nil {
		rb = &repoBuilds{}
		builds[repo] = rb
	}
	etag := rb.etag
	buildsMu.Unlock()

	var body struct {
		Runs []ghRun `json:"workflow_runs"`
	}
	newEtag, changed, err := ghGet(fmt.Sprintf("https://api.github.com/repos/%s/actions/runs?branch=master&per_page=6", repo), etag, &body)
	if err != nil {
		log.Printf("deployer: cannot read builds for %s: %v", repo, err)
		return
	}
	step := ""
	runs := body.Runs
	if !changed {
		buildsMu.Lock()
		runs = rb.runs
		buildsMu.Unlock()
	}
	if len(runs) > 0 && runs[0].Status != "completed" {
		step = currentStep(repo, runs[0].ID)
	}

	buildsMu.Lock()
	defer buildsMu.Unlock()
	if changed {
		rb.etag, rb.runs = newEtag, runs
	}
	rb.step = step
}

// currentStep names the step a running build is on, so "building" can say what
// it is doing — the Release workflows spend most of their time in one or two.
func currentStep(repo string, run int64) string {
	var body struct {
		Jobs []struct {
			Status string `json:"status"`
			Steps  []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"steps"`
		} `json:"jobs"`
	}
	if _, _, err := ghGet(fmt.Sprintf("https://api.github.com/repos/%s/actions/runs/%d/jobs", repo, run), "", &body); err != nil {
		return ""
	}
	for _, j := range body.Jobs {
		for _, st := range j.Steps {
			if st.Status == "in_progress" {
				return strings.TrimPrefix(st.Name, "Run ")
			}
		}
	}
	return ""
}

// ghGet fetches url into out. With an etag it asks only for changes, and
// reports changed=false (out untouched) when there are none.
func ghGet(url, etag string, out any) (string, bool, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if tok := Get().GitHubToken; tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := ghClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return etag, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("github: %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return "", false, err
	}
	return resp.Header.Get("ETag"), true, nil
}

func ghTime(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// deployState is what the deployer knows about one service, gathered once so
// pipelineFor can be tested without a VPS.
type deployState struct {
	tag        string // running now
	liveAt     int64  // when that went in
	deploying  string // tag being installed, if any
	since      int64  // when that install started
	failedTag  string // newest tag that failed to deploy
	failedPerm bool   // and will not be retried on its own
}

func stateOf(s Service) deployState {
	st := deployState{tag: deployedTag(s)}
	if t, err := time.Parse(time.RFC3339, deployedAt(s)); err == nil {
		st.liveAt = t.Unix()
	}
	if d, ok := Deploying(s.Name); ok {
		st.deploying, st.since = d.Tag, d.Since.Unix()
	}
	if rec, ok := readFailure(s); ok {
		st.failedTag, st.failedPerm = rec.Tag, rec.permanent()
	}
	return st
}

// pipelineFor turns a service's newest build and its deploy state into one
// Pipeline. ok is false when there is nothing worth showing: no builds, or a
// push that went live or failed long enough ago to be old news.
func pipelineFor(name string, rb repoBuilds, ds deployState, now int64) (Pipeline, bool) {
	if len(rb.runs) == 0 {
		return Pipeline{}, false
	}
	r := rb.runs[0]
	sha := short(r.HeadSHA)
	title, _, _ := strings.Cut(r.HeadCommit.Message, "\n")
	p := Pipeline{
		Name: name, SHA: sha, Title: title, URL: r.HTMLURL,
		Started: ghTime(r.StartedAt), TypicalBuildSec: typicalBuild(rb.runs),
		TypicalDeploySec: rb.lastDeploySec,
	}
	// Releases are tagged v<n>-<short sha>, which is how a build is matched to
	// the release it made and the deploy that installed it.
	ours := func(tag string) bool { return tag != "" && strings.HasSuffix(tag, "-"+sha) }

	switch {
	case r.Status == "queued" || r.Status == "waiting" || r.Status == "pending":
		p.Stage = "queued"
	case r.Status != "completed":
		p.Stage, p.Step = "building", rb.step
		if strings.Contains(strings.ToLower(rb.step), "release") {
			p.Stage = "releasing"
		}
	case r.Conclusion != "success":
		p.Stage, p.Step = "build_failed", r.Conclusion
		p.BuiltAt = ghTime(r.UpdatedAt)
		if now-p.BuiltAt > int64(showFailedFor.Seconds()) {
			return p, false
		}
	default:
		p.BuiltAt = ghTime(r.UpdatedAt)
		switch {
		case ours(ds.tag):
			p.Stage, p.Tag, p.LiveAt = "live", ds.tag, ds.liveAt
			if now-p.LiveAt > int64(showLiveFor.Seconds()) {
				return p, false
			}
		case ours(ds.deploying):
			p.Stage, p.Tag, p.DeploySince = "deploying", ds.deploying, ds.since
		case ours(ds.failedTag):
			p.Stage, p.Tag, p.Retrying = "deploy_failed", ds.failedTag, !ds.failedPerm
			if ds.failedPerm && now-p.BuiltAt > int64(showFailedFor.Seconds()) {
				return p, false
			}
		default:
			// Released, but the deployer has not started on it: the webhook is a
			// moment away, or another service's deploy holds the fleet lock.
			p.Stage = "waiting"
			if now-p.BuiltAt > int64(showFailedFor.Seconds()) {
				return p, false // a service that is off, or never picked it up
			}
		}
	}
	return p, true
}

// typicalBuild is the median length of the recent successful builds.
func typicalBuild(runs []ghRun) float64 {
	var d []float64
	for _, r := range runs {
		if r.Status == "completed" && r.Conclusion == "success" {
			if s, e := ghTime(r.StartedAt), ghTime(r.UpdatedAt); s > 0 && e >= s {
				d = append(d, float64(e-s))
			}
		}
	}
	if len(d) == 0 {
		return 0
	}
	sort.Float64s(d)
	return d[len(d)/2]
}

// Pipelines lists every push still on its way, plus ones that just landed or
// failed, newest first.
func Pipelines() []Pipeline {
	now := time.Now().Unix()
	out := []Pipeline{}
	for _, s := range Get().Services {
		if !s.Enabled {
			continue
		}
		ds := stateOf(s)
		buildsMu.Lock()
		rb, ok := builds[s.Repo]
		if ok {
			// Remember how long the live release took to deploy, for the next one.
			if len(rb.runs) > 0 && rb.runs[0].Conclusion == "success" && ds.liveAt > 0 &&
				strings.HasSuffix(ds.tag, "-"+short(rb.runs[0].HeadSHA)) {
				if d := ds.liveAt - ghTime(rb.runs[0].UpdatedAt); d > 0 && d < 3600 {
					rb.lastDeploySec = float64(d)
				}
			}
		}
		var copyRB repoBuilds
		if ok {
			copyRB = *rb
		}
		buildsMu.Unlock()
		if p, show := pipelineFor(s.Name, copyRB, ds, now); show {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started > out[j].Started })
	return out
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// HandlePipelines serves Pipelines to the Overview.
func HandlePipelines(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(Pipelines())
}
