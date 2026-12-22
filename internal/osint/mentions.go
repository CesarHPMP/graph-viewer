package osint

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"sort"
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

// Mention is one public post or page a search returned for the value.
type Mention struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Date   string `json:"date,omitempty"`
	Author string `json:"author,omitempty"`
	// Excerpt is the text around the value. Without one the source did not show
	// the value in what it returned: a possible mention, not confirmed.
	Excerpt string `json:"excerpt,omitempty"`
}

// Mentions counts and samples where a value was found.
type Mentions struct {
	Total    int            `json:"total"`              // confirmed
	Counts   map[string]int `json:"counts"`             // confirmed, per source
	Reported map[string]int `json:"reported,omitempty"` // what each source says it has, confirmed or not
	Items    []Mention      `json:"items,omitempty"`
}

const keepMentions = 5 // per value and source, confirmed ones first

// excerpt returns the text around v in the first text that holds it.
func excerpt(v string, texts ...string) string {
	around := regexp.MustCompile(`(?is).{0,60}` + regexp.QuoteMeta(v) + `.{0,60}`)
	for _, t := range texts {
		for _, s := range []string{clean(t), t} { // the value may be only in a link's address
			if e := around.FindString(s); e != "" {
				return clean(e)
			}
		}
	}
	return ""
}

// Links lists a source's mentions, one per line.
func (m *Mentions) Links(source string) string {
	var out []string
	for _, x := range m.Items {
		switch {
		case x.Source != source:
		case x.Excerpt == "":
			out = append(out, "possible mention, not confirmed: "+x.URL+" ("+x.Title+")")
		default:
			out = append(out, x.URL+" ("+x.Title+"): “"+x.Excerpt+"”")
		}
	}
	if n := m.Reported[source]; n > len(out) {
		out = append(out, fmt.Sprintf("the source reports %d in all", n))
	}
	return strings.Join(out, "\n")
}

var mentionNames = []string{"bitcointalk", "hackernews", "reddit", "web"}

var tagRx = regexp.MustCompile(`<[^>]+>`)

func clean(s string) string {
	s = html.UnescapeString(tagRx.ReplaceAllString(s, " "))
	return strings.Join(strings.Fields(s), " ")
}

// mentionSources lists the mention searches this run was asked to make.
func (r *runner) mentionSources() []string {
	if r.cfg.Skip["mentions"] {
		return nil
	}
	srcs := []string{"bitcointalk", "hackernews"}
	if r.cfg.RedditID != "" && r.cfg.RedditSecret != "" {
		srcs = append(srcs, "reddit")
	}
	if r.cfg.WebKey != "" {
		srcs = append(srcs, "web")
	}
	return slices.DeleteFunc(srcs, func(s string) bool { return r.cfg.Skip[s] })
}

func (r *runner) mentions(items []*Finding) {
	active := r.mentionSources()
	if len(active) == 0 {
		return
	}
	r.log.Printf("[mentions] searching %s for each value ...", strings.Join(active, ", "))
	found := 0
	for i, f := range items {
		if r.ctx.Err() != nil {
			return
		}
		m := &Mentions{Counts: map[string]int{}, Reported: map[string]int{}}
		for _, s := range active {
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
			if r.check(f, s, err); err != nil {
				continue
			}
			f.Mentions = m
			if n > 0 {
				m.Reported[s] = n
			}
			sort.SliceStable(got, func(i, j int) bool { return got[i].Excerpt != "" && got[j].Excerpt == "" })
			for i, g := range got {
				if g.Excerpt != "" {
					m.Counts[s]++
					m.Total++
				}
				if i < keepMentions {
					m.Items = append(m.Items, g)
				}
			}
		}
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
	for _, s := range mentionNames {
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
				Content string `json:"content"`
			} `json:"posts"`
		} `json:"data"`
	}
	err := r.getJSON(NinjasticAPI+"/posts?"+url.Values{"content": {v}, "limit": {"5"}}.Encode(), nil, &d)
	if err != nil {
		return 0, nil, err
	}
	_ = crawl.Sleep(r.ctx, 1.05) // 60 a minute
	if d.Result != "success" {
		return 0, nil, fmt.Errorf("ninjastic.space answered %q", d.Result)
	}
	var out []Mention
	for _, p := range d.Data.Posts {
		out = append(out, Mention{Source: "bitcointalk", Title: clean(p.Title), Author: p.Author, Date: p.Date, Excerpt: excerpt(v, p.Content, p.Title),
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
			Comment    string `json:"comment_text"`
			Story      string `json:"story_text"`
			URL        string `json:"url"`
		} `json:"hits"`
	}
	err := r.getJSON(HNAPI+"/search?"+url.Values{"query": {`"` + v + `"`}, "hitsPerPage": {"5"}}.Encode(), nil, &d)
	if err != nil {
		return 0, nil, err
	}
	r.pause()
	var out []Mention
	for _, h := range d.Hits {
		t := h.Title
		if t == "" {
			t = "comment on: " + h.StoryTitle
		}
		out = append(out, Mention{Source: "hackernews", Title: clean(t), Author: h.Author, Date: h.CreatedAt, URL: "https://news.ycombinator.com/item?id=" + h.ObjectID, Excerpt: excerpt(v, h.Comment, h.Story, h.Title, h.URL)})
	}
	return d.NbHits, out, nil
}

func (r *runner) redditToken() (string, error) {
	if r.redditTok != "" && time.Now().Before(r.redditExp) {
		return r.redditTok, nil
	}
	auth := base64.StdEncoding.EncodeToString([]byte(r.cfg.RedditID + ":" + r.cfg.RedditSecret))
	body, code, err := r.send("POST", RedditAuth, []byte("grant_type=client_credentials"), map[string]string{
		"Authorization": "Basic " + auth, "Content-Type": "application/x-www-form-urlencoded", "User-Agent": "graph-viewer/osint (github.com/CesarHPMP/graph-viewer)"})
	if err != nil {
		return "", err
	}
	var t struct {
		Token   string `json:"access_token"`
		Expires int    `json:"expires_in"`
	}
	if code != 200 {
		return "", fmt.Errorf("HTTP %d getting a Reddit token", code)
	}
	if err := json.Unmarshal(body, &t); err != nil || t.Token == "" {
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
					Text      string  `json:"selftext"`
					Link      string  `json:"url"`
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
	if err != nil {
		return 0, nil, err
	}
	_ = crawl.Sleep(r.ctx, 1) // 100 a minute
	var out []Mention
	for _, c := range d.Data.Children {
		x := c.Data
		out = append(out, Mention{Source: "reddit", Title: clean(x.Subreddit + ": " + x.Title), Author: x.Author,
			Date: time.Unix(int64(x.Created), 0).UTC().Format(time.RFC3339), URL: "https://www.reddit.com" + x.Permalink, Excerpt: excerpt(v, x.Text, x.Title, x.Link)})
	}
	return len(out), out, nil
}

// web searches the whole web for the exact value with Brave Search or Tavily.
func (r *runner) web(v string) (int, []Mention, error) {
	var out []Mention
	if r.cfg.WebProvider == "tavily" {
		q, _ := json.Marshal(map[string]any{"query": `"` + v + `"`, "max_results": 10, "search_depth": "basic"})
		body, code, err := r.send("POST", TavilyAPI, q, map[string]string{"Authorization": "Bearer " + r.cfg.WebKey, "Content-Type": "application/json"})
		if err == nil && code != 200 {
			err = fmt.Errorf("HTTP %d", code)
		}
		if err != nil {
			return 0, nil, err
		}
		var d struct {
			Results []struct {
				Title, URL, Content string
			} `json:"results"`
		}
		if err := json.Unmarshal(body, &d); err != nil {
			return 0, nil, err
		}
		for _, x := range d.Results {
			// Tavily matches loosely: keep pages that really contain the value.
			if e := excerpt(v, x.Content, x.Title, x.URL); e != "" {
				out = append(out, Mention{Source: "web", Title: clean(x.Title), URL: x.URL, Excerpt: e})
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
			out = append(out, Mention{Source: "web", Title: clean(x.Title), URL: x.URL, Date: x.Age, Excerpt: excerpt(v, x.Description, x.Title, x.URL)})
		}
	}
	_ = crawl.Sleep(r.ctx, 1.1) // Brave's free plan allows 1 a second
	return len(out), out, nil
}
