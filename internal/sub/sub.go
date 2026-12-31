// Package sub загружает серверы подписки.
package sub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/logx"
)

// Fetch скачивает подписку. Пустая подписка — ошибка, чтобы не стереть прошлый список.
func Fetch(ctx context.Context, url string) ([]links.Profile, *api.SubInfo, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	// Многие панели (Marzban, 3x-ui, Remnawave) отдают нужный формат по User-Agent, как в Android-версии
	req.Header.Set("User-Agent", "v2rayNG/2.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, nil, err
	}
	got := links.ParseMany(string(body))
	slog.Info("подписка загружена", "url", url, "servers", len(got), "took", logx.Since(start))
	if len(got) == 0 {
		return nil, nil, errors.New("в подписке нет поддерживаемых серверов")
	}
	info := ParseUserInfo(resp.Header.Get("subscription-userinfo"))
	title := headerText(resp.Header.Get("profile-title"), 100)
	announce := headerText(resp.Header.Get("announce"), 512)
	if title != "" || announce != "" {
		if info == nil {
			info = &api.SubInfo{}
		}
		info.Title, info.Announce = title, announce
	}
	return got, info, nil
}

func headerText(raw string, limit int) string {
	text := strings.TrimSpace(raw)
	if prefix, encoded, ok := strings.Cut(text, ":"); ok && strings.EqualFold(prefix, "base64") {
		var valid bool
		text, valid = links.DecodeBase64(encoded)
		if !valid || !utf8.ValidString(text) {
			return ""
		}
	}
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)
	r := []rune(strings.TrimSpace(text))
	return string(r[:min(limit, len(r))])
}

// ParseUserInfo разбирает «upload=123; download=456; total=789; expire=1700000000».
func ParseUserInfo(h string) *api.SubInfo {
	if strings.TrimSpace(h) == "" {
		return nil
	}
	var i api.SubInfo
	for _, part := range strings.Split(h, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(k) {
		case "upload":
			i.Upload = n
		case "download":
			i.Download = n
		case "total":
			i.Total = n
		case "expire":
			i.Expire = n
		}
	}
	return &i
}
