package osint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// Mentions: where an address or transaction hash appears in public posts.
// An address found in a forum thread about a scam campaign is often the
// strongest lead an investigation gets.
//
//   - BitcoinTalk, through ninjastic.space's archive of the whole forum (no
//     key, 60 searches a minute).
//   - Hacker News, through Algolia's public search API (no key).
//   - Reddit, with a free "script" app's id and secret (Reddit refuses
//     searches without one).
//   - The web, with a Brave Search or Tavily key (Google's and Bing's search
//     APIs are closed to new users).

var (
	NinjasticAPI = "https://api.ninjastic.space"
	HNAPI        = "https://hn.algolia.com/api/v1"
	RedditAuth   = "https://www.reddit.com/api/v1/access_token"
	RedditAPI    = "https://oauth.reddit.com"
	BraveAPI     = "https://api.search.brave.com/res/v1/web/search"
	TavilyAPI    = "https://api.tavily.com/search"
)

// Mention is one public post or page containing the value.
type Mention struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Date   string `json:"date,omitempty"`
	Author string `json:"author,omitempty"`
}

// Mentions counts and samples where a value was found.
type Mentions struct {
	Total  int            `json:"total"`
	Counts map[string]int `json:"counts"`
	Items  []Mention      `json:"items,omitempty"`
}

const keepMentions = 10 // per value, across sources

var tagRx = regexp.MustCompile(`<[^>]+>`)

func clean(s string) string {
	s = tagRx.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}

func (r *runner) mentions(items []*Finding) {
	srcs := []string{"bitcointalk", "hackernews"}
	if r.cfg.RedditID != "" && r.cfg.RedditSecret != "" {
		srcs = append(srcs, "reddit")
	}
	if r.cfg.WebKey != "" {
		srcs = append(srcs, "web")
	}
	var active []string
	for _, s := range srcs {
		if !r.cfg.Skip[s] {
			active = append(active, s)
		}
	}
	if len(active) == 0 {
		return
	}
	r.log.Printf("[mentions] searching %s for each value ...", strings.Join(active, ", "))
	dead := map[string]bool{}
	found := 0
	for i, f := range items {
		if r.ctx.Err() != nil {
			return
		}
		m := &Mentions{Counts: map[string]int{}}
		for _, s := range active {
			if dead[s] {
				continue
			}
			var n int
			var got []Mention
			var err error
			switch s {
			case "bitcointalk":
				n, got, err = r.bitcointalk(f.Address)
			case "hackernews":
				n, got, err = r.hackernews(f.Address)
			case "reddit":
				n, got, err = r.reddit(f.Address)
			case "web":
				n, got, err = r.web(f.Address)
			}
			if err != nil {
				if r.ctx.Err() != nil {
					return
				}
				f.Errors = append(f.Errors, s+": "+err.Error())
				if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "HTTP 402") {
					dead[s] = true
					r.log.Errorf("  [!] %s refused the request (%v); skipping it for the rest of this run", s, err)
				}
				continue
			}
			if n > 0 {
				m.Counts[s] = n
				m.Total += n
				for _, g := range got {
					if len(m.Items) < keepMentions {
						m.Items = append(m.Items, g)
					}
				}
			}
		}
		f.Mentions = m
		if m.Total > 0 {
			found++
			r.log.Printf("  [mentions] %s: %d (%s)", f.Address, m.Total, CountList(m.Counts))
		}
		if (i+1)%25 == 0 {
			r.log.Printf("[mentions] %d/%d searched", i+1, len(items))
		}
	}
	r.log.Printf("[mentions] %d of %d value(s) are mentioned somewhere", found, len(items))
}

// CountList writes per-source counts, such as "bitcointalk 3, web 1".
func CountList(c map[string]int) string {
	var p []string
	for _, s := range []string{"bitcointalk", "hackernews", "reddit", "web"} {
		if c[s] > 0 {
			p = append(p, fmt.Sprintf("%s %d", s, c[s]))
		}
	}
	return strings.Join(p, ", ")
}

func (r *runner) bitcointalk(v string) (int, []Mention, error) {
	var d struct {
		Result string
		Data   struct {
			Total int `json:"total_results"`
			Posts []struct {
				PostID  int64  `json:"post_id"`
				TopicID int64  `json:"topic_id"`
				Author  string `json:"author"`
				Title   string `json:"title"`
				Date    string `json:"date"`
			} `json:"posts"`
		} `json:"data"`
	}
	err := r.getJSON(NinjasticAPI+"/posts?"+url.Values{"content": {v}, "limit": {"5"}}.Encode(), nil, &d)
	_ = crawl.Sleep(r.ctx, 1.05) // 60 a minute
	if err != nil {
		return 0, nil, err
	}
	var out []Mention
	for _, p := range d.Data.Posts {
		out = append(out, Mention{Source: "bitcointalk", Title: clean(p.Title), Author: p.Author, Date: p.Date,
			URL: fmt.Sprintf("https://bitcointalk.org/index.php?topic=%d.msg%d#msg%d", p.TopicID, p.PostID, p.PostID)})
	}
	return d.Data.Total, out, nil
}

func (r *runner) hackernews(v string) (int, []Mention, error) {
	var d struct {
		NbHits int `json:"nbHits"`
		Hits   []struct {
			ObjectID   string `json:"objectID"`
			Title      string `json:"title"`
			StoryTitle string `json:"story_title"`
			Author     string `json:"author"`
			CreatedAt  string `json:"created_at"`
		} `json:"hits"`
	}
	err := r.getJSON(HNAPI+"/search?"+url.Values{"query": {`"` + v + `"`}, "hitsPerPage": {"5"}}.Encode(), nil, &d)
	r.pause()
	if err != nil {
		return 0, nil, err
	}
	var out []Mention
	for _, h := range d.Hits {
		t := h.Title
		if t == "" {
			t = "comment on: " + h.StoryTitle
		}
		out = append(out, Mention{Source: "hackernews", Title: clean(t), Author: h.Author, Date: h.CreatedAt, URL: "https://news.ycombinator.com/item?id=" + h.ObjectID})
	}
	return d.NbHits, out, nil
}

func (r *runner) redditToken() (string, error) {
	if r.redditTok != "" && time.Now().Before(r.redditExp) {
		return r.redditTok, nil
	}
	req, err := http.NewRequestWithContext(r.ctx, "POST", RedditAuth, strings.NewReader("grant_type=client_credentials"))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(r.cfg.RedditID, r.cfg.RedditSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "graph-viewer/osint (github.com/CesarHPMP/graph-viewer)")
	resp, err := r.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var t struct {
		Token   string `json:"access_token"`
		Expires int    `json:"expires_in"`
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d getting a Reddit token", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil || t.Token == "" {
		return "", fmt.Errorf("HTTP 401: no Reddit token in the answer")
	}
	r.redditTok, r.redditExp = t.Token, time.Now().Add(time.Duration(t.Expires-60)*time.Second)
	return t.Token, nil
}

func (r *runner) reddit(v string) (int, []Mention, error) {
	tok, err := r.redditToken()
	if err != nil {
		return 0, nil, err
	}
	var d struct {
		Data struct {
			Children []struct {
				Data struct {
					Title     string  `json:"title"`
					Permalink string  `json:"permalink"`
					Author    string  `json:"author"`
					Created   float64 `json:"created_utc"`
					Subreddit string  `json:"subreddit_name_prefixed"`
				} `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	err = r.getJSON(RedditAPI+"/search?"+url.Values{"q": {`"` + v + `"`}, "limit": {"25"}, "sort": {"relevance"}}.Encode(),
		map[string]string{"Authorization": "Bearer " + tok, "User-Agent": "graph-viewer/osint (github.com/CesarHPMP/graph-viewer)"}, &d)
	_ = crawl.Sleep(r.ctx, 1) // 100 a minute
	if err != nil {
		return 0, nil, err
	}
	var out []Mention
	for _, c := range d.Data.Children {
		x := c.Data
		out = append(out, Mention{Source: "reddit", Title: clean(x.Subreddit + ": " + x.Title), Author: x.Author,
			Date: time.Unix(int64(x.Created), 0).UTC().Format(time.RFC3339), URL: "https://www.reddit.com" + x.Permalink})
	}
	if len(out) > 5 {
		return len(out), out[:5], nil
	}
	return len(out), out, nil
}

// web searches the whole web for the exact value with Brave Search or Tavily.
func (r *runner) web(v string) (int, []Mention, error) {
	var out []Mention
	if r.cfg.WebProvider == "tavily" {
		body, _ := json.Marshal(map[string]any{"query": `"` + v + `"`, "max_results": 10, "search_depth": "basic"})
		req, err := http.NewRequestWithContext(r.ctx, "POST", TavilyAPI, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+r.cfg.WebKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := r.hc.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return 0, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		var d struct {
			Results []struct {
				Title, URL, Content string
			} `json:"results"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
			return 0, nil, err
		}
		for _, x := range d.Results {
			// Tavily matches loosely: keep pages that really contain the value.
			if strings.Contains(strings.ToLower(x.Content+x.Title+x.URL), strings.ToLower(v)) {
				out = append(out, Mention{Source: "web", Title: clean(x.Title), URL: x.URL})
			}
		}
	} else {
		var d struct {
			Web struct {
				Results []struct {
					Title       string `json:"title"`
					URL         string `json:"url"`
					Description string `json:"description"`
					Age         string `json:"age"`
				} `json:"results"`
			} `json:"web"`
		}
		err := r.getJSON(BraveAPI+"?"+url.Values{"q": {`"` + v + `"`}, "count": {"10"}}.Encode(),
			map[string]string{"X-Subscription-Token": r.cfg.WebKey, "Accept": "application/json"}, &d)
		if err != nil {
			return 0, nil, err
		}
		for _, x := range d.Web.Results {
			out = append(out, Mention{Source: "web", Title: clean(x.Title), URL: x.URL, Date: x.Age})
		}
	}
	_ = crawl.Sleep(r.ctx, 1.1) // Brave's free plan allows 1 a second
	n := len(out)
	if len(out) > 5 {
		out = out[:5]
	}
	return n, out, nil
}
