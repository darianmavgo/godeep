package youtube

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestExtractInitialData(t *testing.T) {
	cases := []struct {
		name string
		html string
		want string
	}{
		{
			name: "var assignment with braces in string",
			html: `<html><script>var ytInitialData = {"title":"hello } world","n":1};</script></html>`,
			want: `{"title":"hello } world","n":1}`,
		},
		{
			name: "window bracket assignment",
			html: `<script>window["ytInitialData"] = {"contents":{"ok":true}};</script>`,
			want: `{"contents":{"ok":true}}`,
		},
		{
			name: "mobile hex-escaped string literal",
			html: `<script>var ytInitialData = '\x7b\x22videoId\x22:\x22jNQXAC9IVRw\x22\x7d';</script>`,
			want: `{"videoId":"jNQXAC9IVRw"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ExtractInitialData([]byte(tc.html))
			if !ok {
				t.Fatalf("ExtractInitialData failed to find payload")
			}
			if string(got) != tc.want {
				t.Fatalf("ExtractInitialData = %s, want %s", string(got), tc.want)
			}
		})
	}

	if _, ok := ExtractInitialData([]byte(`<html><body>no data here</body></html>`)); ok {
		t.Fatal("expected false when ytInitialData is absent")
	}
}

func TestParseBrowseVideos(t *testing.T) {
	sampleJSON := []byte(`{
	  "contents": {
	    "twoColumnSearchResultsRenderer": {
	      "primaryContents": {
	        "sectionListRenderer": {
	          "contents": [
	            {
	              "itemSectionRenderer": {
	                "contents": [
	                  {
	                    "videoRenderer": {
	                      "videoId": "jNQXAC9IVRw",
	                      "title": {"runs": [{"text": "Me at the zoo"}]},
	                      "ownerText": {"runs": [{"text": "jawed"}]},
	                      "lengthText": {"simpleText": "0:19"},
	                      "shortViewCountText": {"simpleText": "350M views"},
	                      "publishedTimeText": {"simpleText": "20 years ago"},
	                      "thumbnail": {
	                        "thumbnails": [
	                          {"url": "https://i.ytimg.com/vi/jNQXAC9IVRw/hqdefault.jpg", "width": 480, "height": 360}
	                        ]
	                      }
	                    }
	                  },
	                  {
	                    "videoRenderer": {
	                      "videoId": "jNQXAC9IVRw",
	                      "title": {"simpleText": "Duplicate should be skipped"}
	                    }
	                  },
	                  {
	                    "gridVideoRenderer": {
	                      "videoId": "aqz-KE-bpKQ",
	                      "title": {"simpleText": "Big Buck Bunny 60fps"},
	                      "shortBylineText": {"runs": [{"text": "Blender"}]},
	                      "thumbnailOverlays": [
	                        {"thumbnailOverlayTimeStatusRenderer": {"text": {"simpleText": "10:35"}}}
	                      ],
	                      "viewCountText": {"simpleText": "20M views"}
	                    }
	                  },
	                  {
	                    "lockupViewModel": {
	                      "contentId": "dQw4w9WgXcQ",
	                      "contentType": "LOCKUP_CONTENT_TYPE_VIDEO",
	                      "metadata": {
	                        "lockupMetadataViewModel": {
	                          "title": {"content": "Modern Lockup Video"},
	                          "metadata": {
	                            "contentMetadataViewModel": {
	                              "metadataRows": [
	                                {"metadataParts": [{"text": {"content": "Channel One"}}]},
	                                {"metadataParts": [{"text": {"content": "1.2M views"}}, {"text": {"content": "2 days ago"}}]}
	                              ]
	                            }
	                          }
	                        }
	                      },
	                      "contentImage": {
	                        "thumbnailViewModel": {
	                          "image": {
	                            "sources": [
	                              {"url": "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg", "width": 320, "height": 180}
	                            ]
	                          },
	                          "overlays": [
	                            {
	                              "thumbnailOverlayBadgeViewModel": {
	                                "thumbnailBadges": [
	                                  {"thumbnailBadgeViewModel": {"text": "3:33"}}
	                                ]
	                              }
	                            }
	                          ]
	                        }
	                      }
	                    }
	                  }
	                ]
	              }
	            }
	          ]
	        }
	      }
	    }
	  }
	}`)

	vids, err := ParseBrowseVideos(sampleJSON, 10)
	if err != nil {
		t.Fatalf("ParseBrowseVideos: %v", err)
	}
	if len(vids) != 3 {
		t.Fatalf("got %d videos, want 3: %+v", len(vids), vids)
	}

	if vids[0].ID != "jNQXAC9IVRw" || vids[0].Title != "Me at the zoo" || vids[0].Author != "jawed" ||
		vids[0].Duration != "0:19" || vids[0].Views != "350M views" || vids[0].Published != "20 years ago" ||
		vids[0].ThumbnailURL != "https://i.ytimg.com/vi/jNQXAC9IVRw/hqdefault.jpg" {
		t.Errorf("unexpected video[0]: %+v", vids[0])
	}
	if vids[1].ID != "aqz-KE-bpKQ" || vids[1].Duration != "10:35" ||
		vids[1].ThumbnailURL != "https://i.ytimg.com/vi/aqz-KE-bpKQ/mqdefault.jpg" {
		t.Errorf("unexpected video[1]: %+v", vids[1])
	}
	if vids[2].ID != "dQw4w9WgXcQ" || vids[2].Title != "Modern Lockup Video" ||
		vids[2].Author != "Channel One" || vids[2].Duration != "3:33" ||
		vids[2].Views != "1.2M views" || vids[2].Published != "2 days ago" {
		t.Errorf("unexpected video[2]: %+v", vids[2])
	}
}

func TestRenderBrowseHTML(t *testing.T) {
	videos := []BrowseVideo{
		{
			ID:        "jNQXAC9IVRw",
			Title:     `Go <script>alert("xss")</script> & Concurrency`,
			Author:    `Gopher & Friends`,
			Duration:  "12:34",
			Views:     "120K views",
			Published: "3 days ago",
		},
	}
	out := RenderBrowseHTML(`<golang & "rocks">`, videos)

	// Must escape XSS payloads in query, title, and author.
	if strings.Contains(out, `<script>alert("xss")</script>`) {
		t.Fatal("rendered HTML contains unescaped script tag")
	}
	if !strings.Contains(out, `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`) {
		t.Fatal("rendered HTML missing escaped title")
	}
	if !strings.Contains(out, `value="&lt;golang &amp; &#34;rocks&#34;&gt;"`) {
		t.Fatal("rendered HTML missing escaped search input value")
	}

	// Must include working GET search form, /watch?v= link, thumbnail, and duration.
	for _, want := range []string{
		`<form class="yt-search" action="https://www.youtube.com/results" method="GET">`,
		`name="search_query"`,
		`<button class="yt-btn" type="submit">Search</button>`,
		`href="https://www.youtube.com/watch?v=jNQXAC9IVRw"`,
		`src="https://i.ytimg.com/vi/jNQXAC9IVRw/mqdefault.jpg"`,
		`<span class="yt-dur">12:34</span>`,
		`120K views · 3 days ago`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered HTML missing %q", want)
		}
	}

	// Empty state renders cleanly.
	empty := RenderBrowseHTML("", nil)
	if !strings.Contains(empty, "No videos found") {
		t.Error("expected empty state message when no videos are supplied")
	}
}

func TestBrowseLiveSearch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live YouTube browse test in -short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hc := &http.Client{Timeout: 20 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.youtube.com/results?search_query=golang", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", webUserAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := hc.Do(req)
	if err != nil {
		t.Fatalf("GET youtube search: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET youtube search HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	initialData, ok := ExtractInitialData(body)
	if !ok {
		t.Fatalf("ExtractInitialData did not find ytInitialData in %d-byte response", len(body))
	}
	videos, err := ParseBrowseVideos(initialData, 24)
	if err != nil {
		t.Fatalf("ParseBrowseVideos: %v", err)
	}
	if len(videos) < 5 {
		t.Fatalf("got %d videos from live search, want >= 5", len(videos))
	}
	for i, v := range videos[:5] {
		if !isVideoID(v.ID) {
			t.Errorf("video[%d] invalid ID %q", i, v.ID)
		}
		if strings.TrimSpace(v.Title) == "" {
			t.Errorf("video[%d] (%s) empty title", i, v.ID)
		}
		if !strings.HasPrefix(v.ThumbnailURL, "https://") {
			t.Errorf("video[%d] (%s) invalid thumbnail %q", i, v.ID, v.ThumbnailURL)
		}
	}
	t.Logf("Live search parsed %d videos; first=%s (%q by %q, %s)",
		len(videos), videos[0].ID, videos[0].Title, videos[0].Author, videos[0].Duration)

	rendered := RenderBrowseHTML("golang", videos)
	if !strings.Contains(rendered, "https://www.youtube.com/watch?v="+videos[0].ID) {
		t.Error("RenderBrowseHTML missing watch link for first live video")
	}

	// Also verify BrowseHome returns >= 5 real videos.
	client := NewClient(hc)
	homeVideos, err := client.BrowseHome(ctx, 12)
	if err != nil {
		t.Fatalf("BrowseHome: %v", err)
	}
	if len(homeVideos) < 5 {
		t.Fatalf("BrowseHome returned %d videos, want >= 5", len(homeVideos))
	}
	t.Logf("BrowseHome returned %d videos; first=%s (%q)", len(homeVideos), homeVideos[0].ID, homeVideos[0].Title)
}
