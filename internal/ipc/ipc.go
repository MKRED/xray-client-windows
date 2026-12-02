// Package ipc — обмен служба ↔ окно: одна JSON-строка запроса, одна строка ответа.
// На Windows — именованный канал, в остальных системах (тесты) — unix-сокет.
package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"
)

// Request — вызов метода службы.
type Request struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response — результат или текст ошибки.
type Response struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Handler обрабатывает один вызов.
type Handler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// Serve принимает соединения, пока не закроют l.
func Serve(l net.Listener, h Handler) error {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go serveConn(c, h)
	}
}

func serveConn(c net.Conn, h Handler) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	enc := json.NewEncoder(c)
	for sc.Scan() {
		var req Request
		var resp Response
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			resp.Error = "неверный запрос: " + err.Error()
		} else if res, err := handle(h, req); err != nil {
			resp.Error = err.Error()
		} else if raw, err := json.Marshal(res); err != nil {
			resp.Error = err.Error()
		} else {
			resp.Result = raw
		}
		if err := enc.Encode(resp); err != nil {
			slog.Warn("ipc: ответ не отправлен", "method", req.Method, "err", err)
			return
		}
	}
}

// handle вызывает обработчик; долгие вызовы пишутся в лог, чтобы было видно, где ждёт окно.
func handle(h Handler, req Request) (any, error) {
	start := time.Now()
	res, err := h(context.Background(), req.Method, req.Params)
	if d := time.Since(start); d > 3*time.Second && req.Method != "connect" && req.Method != "refresh" && req.Method != "exportLogs" {
		slog.Warn("ipc: долгий вызов", "method", req.Method, "took", d.Round(time.Millisecond))
	}
	return res, err
}

// Client — соединение окна со службой; переподключается при обрыве.
type Client struct {
	addr string
	mu   sync.Mutex
	c    net.Conn
	r    *bufio.Reader
}

// NewClient создаёт клиента; соединение откроется при первом вызове.
func NewClient(addr string) *Client { return &Client{addr: addr} }

// ErrNoService — служба не запущена или канал недоступен.
var ErrNoService = errors.New("служба не запущена")

// Call вызывает метод и раскладывает результат в out (может быть nil).
func (cl *Client) Call(ctx context.Context, method string, params, out any) error {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	req := Request{Method: method}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return err
		}
		req.Params = raw
	}
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	var resp Response
	for attempt := 0; ; attempt++ {
		if cl.c == nil {
			c, err := dial(ctx, cl.addr)
			if err != nil {
				return ErrNoService
			}
			cl.c, cl.r = c, bufio.NewReaderSize(c, 64<<10)
		}
		if dl, ok := ctx.Deadline(); ok {
			cl.c.SetDeadline(dl)
		} else {
			cl.c.SetDeadline(time.Now().Add(2 * time.Minute))
		}
		err = cl.roundTrip(line, &resp)
		if err == nil {
			break
		}
		cl.c.Close()
		cl.c = nil
		if attempt > 0 || ctx.Err() != nil {
			return ErrNoService
		}
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	if out != nil && len(resp.Result) > 0 {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}

func (cl *Client) roundTrip(line []byte, resp *Response) error {
	if _, err := cl.c.Write(line); err != nil {
		return err
	}
	raw, err := cl.r.ReadBytes('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, resp)
}

// Close закрывает соединение.
func (cl *Client) Close() {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if cl.c != nil {
		cl.c.Close()
		cl.c = nil
	}
}
