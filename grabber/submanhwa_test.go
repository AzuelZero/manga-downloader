// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package grabber

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

// subManhwaSeriesPage is the series page: its title, the list box and the
// loader holding the series id
func subManhwaSeriesPage(id string) string {
	return `<!DOCTYPE html><html><head><title>SubManhwa</title><script src="/js/colorful/main.js"></script></head>` +
		`<body><h1>  Secret Your Mom </h1><div class="lc-box" id="lc-box"></div><script>` +
		`(function () { var C = {"url":"https://submanhwa.com/lista-capitulos/serie/` + id + `","states":"","manga":` + id + `}; })();</script></body></html>`
}

// subManhwaReaderPage is a reader: its viewer lists the pages, the first with a
// plain src and the rest lazy; the page selector repeats one of them outside it
func subManhwaReaderPage(pages ...string) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html><head><title>Secret Your Mom Capítulo 100.50</title></head><body><h1>Capítulo 100.50</h1>` +
		`<div class="rd-select"><img class="img-responsive" src='https://media1.submanhwa.net/thumb.jpg'></div>` +
		`<div class="rd-viewer viewer-cnt"><div class="rd-wrap">`)
	for i, page := range pages {
		placeholder := `data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7`
		if i%2 == 0 {
			fmt.Fprintf(&b, `<img class="img-responsive" src='%s' alt="p%d"/>`, page, i)
		} else {
			fmt.Fprintf(&b, `<img class="img-responsive lazy-smart" src="%s" data-src='%s' alt="p%d"/>`, placeholder, page, i)
		}
	}
	b.WriteString(`</div></div></body></html>`)

	return b.String()
}

// subManhwaRowHTML is one row as the list endpoint writes it
func subManhwaRowHTML(slug, num, last string) string {
	link := "https://submanhwa.com/serie/" + slug + "/" + last
	return `<div class="lc-row" id="chapter-card-1" data-num="` + num + `">` +
		`<a class="lc-n" href="` + link + `">` + num + `</a>` +
		`<a class="lc-t" href="` + link + `">Capítulo ` + num + `</a></div>`
}

// subManhwaTestServer answers the series page, the list (at most 200 rows per
// request, as the site caps it) and the readers
func subManhwaTestServer(t *testing.T, id string, rows []string, readers map[string]string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/lista-capitulos/serie/"):
			if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
				http.Error(w, "expected the page's XHR", http.StatusBadRequest)
				return
			}
			query := r.URL.Query()
			if query.Get("orden") != "asc" {
				http.Error(w, "expected the oldest first", http.StatusBadRequest)
				return
			}
			offset := 0
			if _, err := fmt.Sscan(query.Get("offset"), &offset); err != nil {
				http.Error(w, "no offset", http.StatusBadRequest)
				return
			}
			end := offset + subManhwaPageLimit
			if end > len(rows) {
				end = len(rows)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(subManhwaList{
				HTML:   strings.Join(rows[min(offset, end):end], ""),
				Offset: end,
				Total:  len(rows),
			})
		case strings.HasPrefix(r.URL.Path, "/serie/secret-your-mom/"):
			body, ok := readers[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
		case strings.HasPrefix(r.URL.Path, "/serie/"):
			_, _ = w.Write([]byte(subManhwaSeriesPage(id)))
		default:
			_, _ = w.Write([]byte(`<html><head><title>SubManhwa</title></head><body></body></html>`))
		}
	}))
	t.Cleanup(srv.Close)

	return srv
}

func TestSubManhwaTest(t *testing.T) {
	srv := subManhwaTestServer(t, "138", nil, map[string]string{
		"/serie/secret-your-mom/100.50": subManhwaReaderPage("https://media1.submanhwa.net/a.jpg"),
	})
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><title>Other</title></head><body><div class="rd-viewer viewer-cnt"></div></body></html>`))
	}))
	t.Cleanup(other.Close)

	cases := map[string]bool{
		srv.URL + "/serie/secret-your-mom":        true,
		srv.URL + "/serie/secret-your-mom/100.50": true,
		srv.URL + "/": false,
		// a viewer with no page selector beside it is another site
		other.URL + "/serie/secret-your-mom": false,
		// an unreachable page is no site
		"http://127.0.0.1:1/serie/secret-your-mom": false,
	}
	for url, want := range cases {
		got, err := NewSubManhwa(&Grabber{URL: url, Settings: &Settings{}, identifyPages: newPageCache()}).Test()
		if err != nil {
			t.Fatalf("Test(%q) error = %v", url, err)
		}
		if got != want {
			t.Errorf("Test(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestSubManhwaFetchChapters(t *testing.T) {
	slug := "secret-your-mom"
	// more rows than one request serves, a half release among the last ones
	rows := make([]string, 0, subManhwaPageLimit+3)
	for n := 1; n <= subManhwaPageLimit+1; n++ {
		rows = append(rows, subManhwaRowHTML(slug, fmt.Sprint(n), fmt.Sprint(n)))
	}
	rows = append(rows, subManhwaRowHTML(slug, "100.5", "100.50"), subManhwaRowHTML(slug, "101", "101"))
	srv := subManhwaTestServer(t, "138", rows, nil)

	m := NewSubManhwa(&Grabber{URL: srv.URL + "/serie/" + slug, Settings: &Settings{}})
	title, err := m.FetchTitle()
	if err != nil || title != "Secret Your Mom" {
		t.Fatalf("FetchTitle() = %q, %v, want %q", title, err, "Secret Your Mom")
	}
	chapters, errs := m.FetchChapters()
	if len(errs) > 0 {
		t.Fatalf("FetchChapters() errors = %v", errs)
	}
	if len(chapters) != len(rows) {
		t.Fatalf("FetchChapters() = %d chapters, want %d", len(chapters), len(rows))
	}

	want := []struct {
		id     string
		number float64
		title  string
	}{
		{"/serie/secret-your-mom/1", 1, "Capítulo 1"},
		{"/serie/secret-your-mom/201", 201, "Capítulo 201"},
		// its link says 100.50: the number is the row's, not the link's
		{"/serie/secret-your-mom/100.50", 100.5, "Capítulo 100.5"},
	}
	// the first row, the first of the second request and the half release
	positions := []int{0, subManhwaPageLimit, subManhwaPageLimit + 1}
	for i, w := range want {
		c := chapters[positions[i]].(*SubManhwaChapter)
		if c.ID != w.id || c.GetNumber() != w.number || c.Title != w.title {
			t.Errorf("chapter %d = {ID %q, number %v, title %q}, want {%q, %v, %q}",
				positions[i], c.ID, c.GetNumber(), c.Title, w.id, w.number, w.title)
		}
		if c.Language != "es" {
			t.Errorf("chapter language = %q, want es", c.Language)
		}
	}

	// a series link names nothing
	if got := m.LinkedID(); got != "" {
		t.Errorf("LinkedID(series) = %q, want \"\"", got)
	}
}

func TestSubManhwaFetchChapter(t *testing.T) {
	pages := []string{
		"https://media1.submanhwa.net/1.jpg",
		"https://media1.submanhwa.net/2.jpg",
		"https://media3.submanhwa.net/3.jpg",
	}
	srv := subManhwaTestServer(t, "138", []string{subManhwaRowHTML("secret-your-mom", "100.5", "100.50")},
		map[string]string{"/serie/secret-your-mom/100.50": subManhwaReaderPage(pages...)})

	m := NewSubManhwa(&Grabber{URL: srv.URL + "/serie/secret-your-mom/100.50", Settings: &Settings{}})
	chapters, errs := m.FetchChapters()
	if len(errs) > 0 {
		t.Fatalf("FetchChapters() errors = %v", errs)
	}

	chapter, err := m.FetchChapter(chapters[0])
	if err != nil {
		t.Fatalf("FetchChapter() error = %v", err)
	}
	// the selector's thumbnail is outside the viewer, and the first page is
	// never lazy
	if chapter.PagesCount != 3 || len(chapter.Pages) != 3 {
		t.Fatalf("FetchChapter() pages = %d, want 3", len(chapter.Pages))
	}
	for i, page := range pages {
		if chapter.Pages[i].URL != page {
			t.Errorf("page %d URL = %q, want %q", i+1, chapter.Pages[i].URL, page)
		}
	}
	if chapter.ID != "/serie/secret-your-mom/100.50" || chapter.GetNumber() != 100.5 || chapter.Title != "Capítulo 100.5" {
		t.Errorf("fetched = ID %q, number %v, title %q", chapter.ID, chapter.GetNumber(), chapter.Title)
	}

	// a reader whose viewer lists no page is an error, not an empty archive
	empty := subManhwaTestServer(t, "138", nil, map[string]string{"/serie/secret-your-mom/1": subManhwaReaderPage()})
	m2 := NewSubManhwa(&Grabber{URL: empty.URL + "/serie/secret-your-mom", Settings: &Settings{}})
	gone := &SubManhwaChapter{Chapter{Number: 1, ID: "/serie/secret-your-mom/1", Title: "Capítulo 1"}}
	if _, err := m2.FetchChapter(gone); err == nil {
		t.Error("FetchChapter(a reader with no pages) error = nil, want an error")
	}
}

func TestSubManhwaLinkedID(t *testing.T) {
	rows := []string{subManhwaRowHTML("secret-your-mom", "5", "5"), subManhwaRowHTML("secret-your-mom", "100.5", "100.50")}
	srv := subManhwaTestServer(t, "138", rows, nil)

	cases := map[string]string{
		srv.URL + "/serie/secret-your-mom": "",
		// a slash or a query doesn't change the release a link lands on
		srv.URL + "/serie/secret-your-mom/5":      "/serie/secret-your-mom/5",
		srv.URL + "/serie/secret-your-mom/5/":     "/serie/secret-your-mom/5",
		srv.URL + "/serie/secret-your-mom/5?x=1":  "/serie/secret-your-mom/5",
		srv.URL + "/serie/secret-your-mom/5#frag": "/serie/secret-your-mom/5",
		srv.URL + "/serie/secret-your-mom/100.50": "/serie/secret-your-mom/100.50",
	}
	for url, want := range cases {
		// link holds the URL as pasted, as NewSite keeps it. The ID is the
		// link's path as written; LinkedIndex sees past a slash or a query
		m := NewSubManhwa(&Grabber{URL: url, link: url, Settings: &Settings{}})
		chapters, errs := m.FetchChapters()
		if len(errs) > 0 {
			t.Fatalf("FetchChapters(%q) errors = %v", url, errs)
		}
		if got := m.LinkedID(); (got == "") != (want == "") {
			t.Errorf("LinkedID(%q) = %q, want a release named: %v", url, got, want != "")
		}
		index, named := LinkedIndex(m, chapters)
		if want == "" {
			if named {
				t.Errorf("LinkedIndex(%q) named a release from a series link", url)
			}
		} else if !named || chapters[index].(*SubManhwaChapter).ID != want {
			t.Errorf("LinkedIndex(%q) = %d, %v, want the release %q", url, index, named, want)
		}
	}
}

// TestSubManhwaLinkRoundTrip pastes a listed reader's URL and expects the
// link to land on that release
func TestSubManhwaLinkRoundTrip(t *testing.T) {
	rows := []string{subManhwaRowHTML("secret-your-mom", "5", "5"), subManhwaRowHTML("secret-your-mom", "6", "6")}
	srv := subManhwaTestServer(t, "138", rows, map[string]string{
		"/serie/secret-your-mom/6": subManhwaReaderPage("https://media1.submanhwa.net/a.jpg"),
	})
	site, errs := NewSite(srv.URL+"/serie/secret-your-mom/6", &Settings{})
	if len(errs) > 0 {
		t.Fatalf("NewSite() errors = %v", errs)
	}
	if _, ok := site.(*SubManhwa); !ok {
		t.Fatalf("NewSite() = %T, want *SubManhwa", site)
	}
	chapters, errs := site.FetchChapters()
	if len(errs) > 0 {
		t.Fatalf("FetchChapters() errors = %v", errs)
	}
	index, named := LinkedIndex(site, chapters)
	if !named || index != 1 {
		t.Fatalf("LinkedIndex() = %d, %v, want 1, true", index, named)
	}
}

func TestSubManhwaSeriesPageCaches(t *testing.T) {
	srv := subManhwaTestServer(t, "138", nil, nil)
	m := NewSubManhwa(&Grabber{URL: srv.URL + "/serie/secret-your-mom", Settings: &Settings{}})
	first, err := m.seriesPage()
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.seriesPage()
	if err != nil || first != second {
		t.Errorf("seriesPage() fetched the page twice or failed: %v", err)
	}
	if _, ok := interface{}(first).(*goquery.Document); !ok {
		t.Errorf("seriesPage() = %T, want *goquery.Document", first)
	}
}
