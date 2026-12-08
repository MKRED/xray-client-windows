package update

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// ReleaseAPI — релиз по тегу.
const ReleaseAPI = "https://api.github.com/repos/MKRED/xray-client-windows/releases/tags/v"

var (
	notesBy   = regexp.MustCompile(`\s+by @\S+ in https?://\S+$`)
	notesPR   = regexp.MustCompile(`\s*\(#\d+\)$`)
	notesVer  = regexp.MustCompile(`^\d+\.\d+\.\d+:\s*`)
	notesLink = regexp.MustCompile(`https?://\S+`)
)

// CleanNotes превращает описание релиза (из «Generate release notes») в список строк
// для окна: только пункты изменений, без авторов, ссылок и номеров PR.
func CleanNotes(body string) []string {
	out := []string{}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "* ") && !strings.HasPrefix(line, "- ") {
			continue
		}
		line = strings.TrimSpace(line[2:])
		if strings.HasPrefix(line, "@") || strings.HasPrefix(strings.ToLower(line), "full changelog") {
			continue
		}
		line = notesBy.ReplaceAllString(line, "")
		line = notesPR.ReplaceAllString(line, "")
		line = notesVer.ReplaceAllString(line, "")
		line = strings.TrimSpace(notesLink.ReplaceAllString(line, ""))
		if line != "" {
			out = append(out, line)
		}
		if len(out) == 8 {
			break
		}
	}
	return out
}

// Notes — что нового в версии ver по релизу на GitHub (пусто, если не получилось).
func Notes(ctx context.Context, api, ver string) []string {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+ver, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "crossway-windows")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var r struct {
		Body string `json:"body"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r) != nil {
		return nil
	}
	return CleanNotes(r.Body)
}
