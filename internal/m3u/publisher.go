package m3u

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

var videoIDPattern = regexp.MustCompile(`(?im)(?:🆔\s*ID|\bID)\s*:\s*([A-Za-z0-9][A-Za-z0-9_-]{1,127})`)
var typePattern = regexp.MustCompile(`(?im)^\s*(?:type|category)\s*:\s*(.+?)\s*$`)

type entry struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	StreamURL   string `json:"stream_url"`
	Thumbnail   string `json:"thumbnail"`
	Category    string `json:"category"`
	Description string `json:"description,omitempty"`
	FileName    string `json:"file_name,omitempty"`
	FileSize    int64  `json:"file_size,omitempty"`
	MimeType    string `json:"mime_type,omitempty"`
}

func ExtractVideoID(caption string) string {
	match := videoIDPattern.FindStringSubmatch(caption)
	if len(match) != 2 {
		return ""
	}
	return strings.TrimSpace(match[1])
}

// ExtractCategory prioritizes the structured Type/Category line, then exact hashtags.
func ExtractCategory(caption string) string {
	if match := typePattern.FindStringSubmatch(caption); len(match) == 2 {
		value := strings.ToLower(strings.TrimSpace(match[1]))
		value = strings.NewReplacer("_", " ", "-", " ").Replace(value)
		switch {
		case value == "series short drama" || value == "series shortdrama" || value == "series drama":
			return "series_short_drama"
		case value == "short drama" || value == "drama" || value == "shortdrama":
			return "short_drama"
		case value == "vod" || value == "movie" || value == "movies" || value == "series" || value == "tv series":
			return "vod"
		case value == "music" || value == "song" || value == "music video":
			return "music"
		}
	}

	lower := strings.ToLower(caption)
	switch {
	case regexp.MustCompile(`(?i)#(?:series[_ -]?short[_ -]?drama|series[_ -]?drama)\b`).MatchString(lower):
		return "series_short_drama"
	case regexp.MustCompile(`(?i)#(?:short[_ -]?drama|drama)\b`).MatchString(lower),
		strings.Contains(caption, "#شورت_دراما"), strings.Contains(caption, "#دراما"):
		return "short_drama"
	case regexp.MustCompile(`(?i)#(?:vod|movie|movies|series)\b`).MatchString(lower):
		return "vod"
	case regexp.MustCompile(`(?i)#(?:music|song|music_video)\b`).MatchString(lower):
		return "music"
	default:
		return ""
	}
}

// Publish upserts one video by its ReelRelay ID.
func Publish(id, title, category, description, streamURL, fileName string, fileSize int64, mimeType string) error {
	endpoint := strings.TrimRight(os.Getenv("M3U_UPDATE_URL"), "/")
	secret := os.Getenv("M3U_ADMIN_SECRET")
	if endpoint == "" || secret == "" {
		return fmt.Errorf("M3U_UPDATE_URL and M3U_ADMIN_SECRET must be configured")
	}
	if id == "" || title == "" || !strings.HasPrefix(streamURL, "https://") {
		return fmt.Errorf("invalid M3U entry")
	}
	if category != "short_drama" && category != "series_short_drama" && category != "vod" && category != "music" {
		return fmt.Errorf("unsupported video category %q", category)
	}

	thumbnail := fmt.Sprintf("https://i.ytimg.com/vi_webp/%s/maxresdefault.webp", id)
	payload, err := json.Marshal(entry{ID: id, Title: title, Category: category, Description: description, StreamURL: streamURL, Thumbnail: thumbnail, FileName: fileName, FileSize: fileSize, MimeType: mimeType})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Cloudflare M3U update returned HTTP %d", resp.StatusCode)
	}
	return nil
}
