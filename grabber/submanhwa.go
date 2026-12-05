// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package grabber

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/elboletaire/manga-downloader/http"
)

// SubManhwa is a grabber for submanhwa.com (Spanish). The series page renders
// its newest rows only; the whole list is served as HTML by the same site's
// lista-capitulos endpoint, 200 rows at most per request. A reader is plain
// HTML, each page an img.img-responsive whose URL sits in data-src.
type SubManhwa struct {
	*Grabber
	// page is the series page, fetched once for its title and its series id
	page *goquery.Document
}

// subManhwaSeriesRe captures the slug of a series URL, /serie/{slug}
var subManhwaSeriesRe = regexp.MustCompile(`^/serie/([^/?#]+)/?$`)

// subManhwaPathRe matches a series or reader path: a reader is /serie/{slug}/{n},
// one segment more than its series
var subManhwaPathRe = regexp.MustCompile(`^(/serie/[^/?#]+)(?:/[^/?#]+)?/?$`)

// subManhwaConfigRe captures the series id of the page's list loader
var subManhwaConfigRe = regexp.MustCompile(`"url":\s*"[^"]*/lista-capitulos/serie/(\d+)"`)

// subManhwaPageLimit is the most rows the list endpoint answers, whatever is asked
const subManhwaPageLimit = 200

func NewSubManhwa(g *Grabber) *SubManhwa {
	return &SubManhwa{Grabber: g}
}

// SubManhwaChapter represents a SubManhwa release
type SubManhwaChapter struct {
	Chapter
}

// subManhwaSlug returns the series slug of a series or reader URL, "" for
// anything else
func subManhwaSlug(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	match := subManhwaPathRe.FindStringSubmatch(u.Path)
	if len(match) < 2 {
		return ""
	}
	return strings.TrimPrefix(match[1], "/serie/")
}

// LinkedID returns the path ID of a reader link, "" for a series link
func (m *SubManhwa) LinkedID() string {
	return m.pathLinkedID(m.URL)
}

// Test returns true when the page is one of the site's, by its markup: the
// series page's list box and list loader, or the reader's viewer and page
// selector. The page is shared with the other markup testers.
func (m *SubManhwa) Test() (bool, error) {
	body, err := m.identifyPage(m.URL)
	if err != nil {
		return false, nil
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		return false, nil
	}
	series := doc.Find("#lc-box").Length() == 1 && strings.Contains(body, "/lista-capitulos/serie/")
	reader := doc.Find(".rd-viewer.viewer-cnt").Length() == 1 && doc.Find(".rd-select").Length() > 0

	return series || reader, nil
}

// resolveSeriesURL turns a reader URL into its series URL, read from the URL
// alone, so a reader link costs the same one page fetch as a series link
func (m *SubManhwa) resolveSeriesURL() error {
	u, err := url.Parse(m.URL)
	if err != nil {
		return err
	}
	match := subManhwaPathRe.FindStringSubmatch(u.Path)
	if len(match) < 2 {
		return errSeriesNotFound(m.URL)
	}

	m.URL = m.BaseUrl() + match[1]
	return nil
}

// seriesPage returns the series page, fetching it once
func (m *SubManhwa) seriesPage() (*goquery.Document, error) {
	if m.page != nil {
		return m.page, nil
	}
	if err := m.resolveSeriesURL(); err != nil {
		return nil, err
	}

	body, err := http.Get(http.RequestParams{URL: m.URL})
	if err != nil {
		return nil, err
	}
	defer body.Close()

	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return nil, err
	}
	m.page = doc

	return m.page, nil
}

// FetchTitle returns the series title
func (m *SubManhwa) FetchTitle() (string, error) {
	page, err := m.seriesPage()
	if err != nil {
		return "", err
	}

	return sanitizeTitle(page.Find("h1").First().Text()), nil
}

// subManhwaList is the list endpoint's answer: the rows asked for, and where
// the next request starts, next being the list's length once it's all served
type subManhwaList struct {
	HTML   string `json:"html"`
	Offset int    `json:"offset"`
	Total  int    `json:"total"`
}

// subManhwaListURL builds one page of the list, oldest first
func subManhwaListURL(base string, id string, offset int) string {
	query := url.Values{}
	query.Set("orden", "asc")
	query.Set("offset", strconv.Itoa(offset))
	query.Set("limit", strconv.Itoa(subManhwaPageLimit))
	query.Set("vol", "0")
	query.Set("dl", "0")
	query.Set("up", "0")

	return base + "/lista-capitulos/serie/" + id + "?" + query.Encode()
}

// FetchChapters walks the list until it's served whole, one release per row
func (m *SubManhwa) FetchChapters() (chapters Filterables, errs []error) {
	page, err := m.seriesPage()
	if err != nil {
		return nil, []error{err}
	}
	raw, err := page.Html()
	if err != nil {
		return nil, []error{err}
	}
	match := subManhwaConfigRe.FindStringSubmatch(raw)
	if len(match) < 2 {
		return nil, []error{errSeriesNotFound(m.URL)}
	}

	for offset := 0; ; {
		body, err := http.Get(http.RequestParams{
			URL:     subManhwaListURL(m.BaseUrl(), match[1], offset),
			Headers: map[string]string{"X-Requested-With": "XMLHttpRequest"},
		})
		if err != nil {
			return nil, []error{err}
		}

		var list subManhwaList
		err = json.NewDecoder(body).Decode(&list)
		body.Close()
		if err != nil {
			return nil, []error{err}
		}

		doc, err := goquery.NewDocumentFromReader(strings.NewReader(list.HTML))
		if err != nil {
			return nil, []error{err}
		}
		rows := doc.Find("div.lc-row[data-num]")
		if rows.Length() == 0 {
			break
		}

		rows.Each(func(_ int, row *goquery.Selection) {
			href, ok := row.Find("a.lc-n[href]").Attr("href")
			if !ok {
				return
			}
			// the number is the row's own, written bare ("100.5"): a half
			// release lives at /100.50, so the link can't be read for it
			number, err := strconv.ParseFloat(row.AttrOr("data-num", ""), 64)
			if err != nil {
				return
			}

			chapters = append(chapters, &SubManhwaChapter{Chapter{
				Number:   number,
				ID:       chapterURLID(href),
				Title:    sanitizeTitle(row.Find("a.lc-t").First().Text()),
				Language: "es",
			}})
		})

		if list.Offset <= offset || list.Offset >= list.Total {
			break
		}
		offset = list.Offset
	}

	return chapters, nil
}

// FetchChapter fetches the reader page, whose viewer lists every page
func (m *SubManhwa) FetchChapter(f Filterable) (*Chapter, error) {
	listed := f.(*SubManhwaChapter)

	body, err := http.Get(http.RequestParams{URL: m.BaseUrl() + listed.ID})
	if err != nil {
		return nil, err
	}
	defer body.Close()

	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return nil, err
	}

	chapter := &Chapter{
		Title:    listed.Title,
		Label:    labelOf(f),
		Number:   listed.Number,
		Language: "es",
		ID:       listed.ID,
	}
	doc.Find(".rd-viewer img.img-responsive").Each(func(_ int, img *goquery.Selection) {
		image := img.AttrOr("data-src", "")
		if image == "" {
			image = img.AttrOr("src", "")
		}
		if strings.HasPrefix(image, "http") {
			chapter.Pages = append(chapter.Pages, Page{
				Number: int64(len(chapter.Pages) + 1),
				URL:    image,
			})
		}
	})
	chapter.PagesCount = int64(len(chapter.Pages))
	if chapter.PagesCount == 0 {
		return nil, fmt.Errorf("%s has no pages on submanhwa.com", ChapterLabel(f))
	}

	return chapter, nil
}
