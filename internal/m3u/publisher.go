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

type entry struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	StreamURL string `json:"stream_url"`
	Thumbnail string `json:"thumbnail"`
	Description string `json:"description,omitempty"`
	FileName string `json:"file_name,omitempty"`
	FileSize int64 `json:"file_size,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

func ExtractVideoID(caption string) string {
	match := videoIDPattern.FindStringSubmatch(caption)
	if len(match) != 2 {
		return ""
	}
	return strings.TrimSpace(match[1])
}

// Publish upserts one video by its ReelRelay ID. Cloudflare KV uses that ID
// as the key, so retries update the same entry instead of creating duplicates.
func Publish(id, title, description, streamURL, fileName string, fileSize int64, mimeType string) error {
	endpoint := strings.TrimRight(os.Getenv("M3U_UPDATE_URL"), "/")
	// Reuse the admin credential: it is already shared with the Worker and
	// avoids two independently managed secrets drifting out of sync.
	secret := os.Getenv("M3U_ADMIN_SECRET")
	if endpoint == "" || secret == "" {
		return fmt.Errorf("M3U_UPDATE_URL and M3U_ADMIN_SECRET must be configured")
	}
	if id == "" || title == "" || !strings.HasPrefix(streamURL, "https://") {
		return fmt.Errorf("invalid M3U entry")
	}

	thumbnail := fmt.Sprintf("https://i.ytimg.com/vi_webp/%s/maxresdefault.webp", id)
	payload, err := json.Marshal(entry{ID: id, Title: title, Description: description, StreamURL: streamURL, Thumbnail: thumbnail, FileName: fileName, FileSize: fileSize, MimeType: mimeType})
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
