package forges

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const maxResponseBytes = 2 << 20

// Status is what a card shows for one linked pull or merge request.
type Status struct {
	URL       string `json:"url"`
	Title     string `json:"title,omitempty"`
	State     string `json:"state,omitempty"`
	CI        string `json:"ci,omitempty"`
	Approvals int    `json:"approvals"`
	Error     string `json:"error,omitempty"`
	FetchedAt int64  `json:"fetched_at"`
}

func ignoreNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func sameHost(base, host string) bool {
	u, err := url.Parse(base)
	return err == nil && strings.EqualFold(u.Host, host)
}

// get reads one JSON document; only GET is ever sent, so nothing on the forge changes.
func (s *Service) get(ctx context.Context, rawURL string, header http.Header, out any) error {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header = header
	req.Header.Set("User-Agent", "Artifold-Forge/1")
	resp, err := s.d.Client.Do(req)
	if err != nil {
		return errors.New("không kết nối được máy chủ")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
		return fmt.Errorf("máy chủ trả về %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(out)
}

func (s *Service) fetch(ctx context.Context, c credential, l Link) (Status, error) {
	if l.Provider == GitHub {
		return s.fetchGitHub(ctx, c, l)
	}
	return s.fetchGitLab(ctx, c, l)
}

func (s *Service) fetchGitHub(ctx context.Context, c credential, l Link) (Status, error) {
	h := http.Header{"Authorization": {"Bearer " + c.token}, "Accept": {"application/vnd.github+json"}, "X-Github-Api-Version": {"2022-11-28"}}
	repo := strings.TrimRight(s.d.GitHubAPI, "/") + "/repos/" + l.Repo
	var pr struct {
		State  string `json:"state"`
		Merged bool   `json:"merged"`
		Title  string `json:"title"`
		Head   struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	n := strconv.Itoa(l.Number)
	if err := s.get(ctx, repo+"/pulls/"+n, h, &pr); err != nil {
		return Status{}, err
	}
	st := Status{URL: l.URL, Title: pr.Title, State: pr.State}
	if pr.Merged {
		st.State = "merged"
	}
	var checks struct {
		Runs []struct{ Status, Conclusion string } `json:"check_runs"`
	}
	var combined struct {
		State string `json:"state"`
		Total int    `json:"total_count"`
	}
	if pr.Head.SHA != "" && !strings.ContainsAny(pr.Head.SHA, "/?#") {
		if err := s.get(ctx, repo+"/commits/"+pr.Head.SHA+"/check-runs", h, &checks); err != nil {
			return Status{}, err
		}
		if err := s.get(ctx, repo+"/commits/"+pr.Head.SHA+"/status", h, &combined); err != nil {
			return Status{}, err
		}
	}
	var states []string
	for _, r := range checks.Runs {
		switch {
		case r.Status != "completed":
			states = append(states, "pending")
		case r.Conclusion == "failure" || r.Conclusion == "timed_out" || r.Conclusion == "cancelled" || r.Conclusion == "action_required":
			states = append(states, "failure")
		default:
			states = append(states, "success")
		}
	}
	if combined.Total > 0 {
		states = append(states, map[string]string{"error": "failure", "failure": "failure", "pending": "pending", "success": "success"}[combined.State])
	}
	st.CI = summarize(states)
	var reviews []struct {
		User struct {
			Login string `json:"login"`
		} `json:"user"`
		State string `json:"state"`
	}
	if err := s.get(ctx, repo+"/pulls/"+n+"/reviews?per_page=100", h, &reviews); err != nil {
		return Status{}, err
	}
	latest := map[string]string{}
	for _, r := range reviews {
		if r.State != "COMMENTED" {
			latest[r.User.Login] = r.State
		}
	}
	for _, state := range latest {
		if state == "APPROVED" {
			st.Approvals++
		}
	}
	return st, nil
}

func summarize(states []string) string {
	out := ""
	for _, s := range states {
		switch {
		case s == "failure":
			return "failure"
		case s == "pending":
			out = "pending"
		case s == "success" && out == "":
			out = "success"
		}
	}
	return out
}

func (s *Service) fetchGitLab(ctx context.Context, c credential, l Link) (Status, error) {
	base, err := url.Parse(c.base)
	if err != nil {
		return Status{}, err
	}
	prefix := strings.Trim(base.Path, "/")
	project := l.Repo
	if prefix != "" {
		var ok bool
		if project, ok = strings.CutPrefix(project, prefix+"/"); !ok {
			return Status{}, errors.New("liên kết không thuộc máy chủ GitLab của bạn")
		}
	}
	h := http.Header{"Private-Token": {c.token}}
	mr := strings.TrimRight(c.base, "/") + "/api/v4/projects/" + url.PathEscape(project) + "/merge_requests/" + strconv.Itoa(l.Number)
	var m struct {
		State    string `json:"state"`
		Title    string `json:"title"`
		Pipeline *struct {
			Status string `json:"status"`
		} `json:"head_pipeline"`
	}
	if err := s.get(ctx, mr, h, &m); err != nil {
		return Status{}, err
	}
	st := Status{URL: l.URL, Title: m.Title, State: map[string]string{"opened": "open", "locked": "open"}[m.State]}
	if st.State == "" {
		st.State = m.State
	}
	if m.Pipeline != nil {
		switch m.Pipeline.Status {
		case "success":
			st.CI = "success"
		case "failed", "canceled":
			st.CI = "failure"
		case "skipped", "":
		default:
			st.CI = "pending"
		}
	}
	var approvals struct {
		ApprovedBy []json.RawMessage `json:"approved_by"`
	}
	if err := s.get(ctx, mr+"/approvals", h, &approvals); err != nil {
		return Status{}, err
	}
	st.Approvals = len(approvals.ApprovedBy)
	return st, nil
}
