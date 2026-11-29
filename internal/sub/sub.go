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
	return got, ParseUserInfo(resp.Header.Get("subscription-userinfo")), nil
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
