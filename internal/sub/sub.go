// Package sub загружает серверы из подписки и ручных ссылок.
package sub

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/logx"
)

// Collect — серверы из ручных ссылок и подписки (если она задана).
func Collect(ctx context.Context, subscription string, manual []string) ([]links.Profile, error) {
	var out []links.Profile
	for _, l := range manual {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		p, err := links.Parse(l)
		if err != nil {
			slog.Warn("ссылка не разобрана", "link", l, "err", err)
			continue
		}
		out = append(out, p)
	}
	if subscription == "" {
		return out, nil
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, subscription, nil)
	if err != nil {
		return nil, fmt.Errorf("подписка: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("подписка: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("подписка: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("подписка: %w", err)
	}
	got := links.ParseMany(string(body))
	slog.Info("подписка загружена", "url", subscription, "servers", len(got), "took", logx.Since(start))
	return append(out, got...), nil
}
