package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elvinyao/go-service-platform/internal/model"
	"github.com/elvinyao/go-service-platform/pkg/ruleengine"

	"github.com/gorilla/websocket"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func testHTTPClient(status int, body string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
			Request:    request,
		}, nil
	})}
}

func TestServiceStopsHonorCanceledContext(t *testing.T) {
	t.Run("WebSocket", func(t *testing.T) {
		svc := NewWebSocketService(WebSocketInputServiceName, "WorkflowEngine", WebSocketConfig{}, "test")
		svc.LockRunning(true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if err := svc.Stop(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("stop error = %v, want context canceled", err)
		}
	})

	t.Run("Confluence", func(t *testing.T) {
		svc := NewConfluenceSettingsService(
			ConfluenceSettingsServiceName,
			"WorkflowEngine",
			ConfluenceSettingsConfig{},
			"test",
		)
		svc.LockRunning(true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if err := svc.Stop(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("stop error = %v, want context canceled", err)
		}
	})
}

func TestConfluencePeriodicRefreshCancelsWithoutHoldingServiceLock(t *testing.T) {
	settingsJSON := mustSettingsJSON(t, []map[string]interface{}{{
		"event_type":       "AAA",
		"channel_id":       "alerts",
		"message_template": "Event {{.Content}}",
		"enabled":          true,
	}})
	pageJSON, err := json.Marshal(map[string]interface{}{
		"body": map[string]interface{}{
			"storage": map[string]interface{}{"value": settingsJSON},
		},
	})
	if err != nil {
		t.Fatalf("marshal page: %v", err)
	}

	refreshStarted := make(chan struct{})
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(string(pageJSON))),
				Header:     make(http.Header),
			}, nil
		}
		close(refreshStarted)
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}

	svc := NewConfluenceSettingsService(
		ConfluenceSettingsServiceName,
		"WorkflowEngine",
		ConfluenceSettingsConfig{
			APIEndpoint:     "http://confluence.test",
			PageID:          "settings-page-1",
			RefreshInterval: 10 * time.Millisecond,
		},
		"test",
	)
	svc.httpClient = client
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-refreshStarted:
	case <-time.After(time.Second):
		t.Fatalf("periodic refresh did not start")
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := svc.Stop(stopCtx); err != nil {
		t.Fatalf("stop during refresh: %v", err)
	}
}

func TestWebSocketMessageHandlerAppliesBackpressure(t *testing.T) {
	svc := NewWebSocketService(WebSocketInputServiceName, "WorkflowEngine", WebSocketConfig{}, "test")
	svc.LockRunning(true)
	handlerStarted := make(chan struct{})
	releaseHandler := make(chan struct{})
	svc.OnMessage(func(ruleengine.Message) {
		close(handlerStarted)
		<-releaseHandler
	})

	processed := make(chan error, 1)
	go func() {
		processed <- svc.ProcessIncomingMessage(context.Background(), ruleengine.Message{ID: "m1"})
	}()

	select {
	case <-handlerStarted:
	case <-time.After(time.Second):
		t.Fatalf("message handler did not start")
	}
	select {
	case err := <-processed:
		t.Fatalf("message processing returned before handler release: %v", err)
	default:
	}

	close(releaseHandler)
	select {
	case err := <-processed:
		if err != nil {
			t.Fatalf("process message: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatalf("message processing did not finish")
	}
}

func TestServiceEndpointsNormalizeTrailingSlashes(t *testing.T) {
	if got := webSocketEndpoint(WebSocketConfig{ServerURL: "ws://example.test/", Path: "/ws"}); got != "ws://example.test/ws" {
		t.Fatalf("WebSocket endpoint = %q", got)
	}

	var requestedURL string
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requestedURL = request.URL.String()
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"body":{"storage":{"value":"{\"rules\":[]}"}}}`)),
			Header:     make(http.Header),
		}, nil
	})}
	if _, err := fetchConfluenceSettings(context.Background(), client, "http://example.test/", "settings-page-1"); err != nil {
		t.Fatalf("fetch settings: %v", err)
	}
	if requestedURL != "http://example.test/rest/api/content/settings-page-1" {
		t.Fatalf("Confluence endpoint = %q", requestedURL)
	}
}

func TestConfluenceSettingsServiceFetchReturnsErrorForNon200(t *testing.T) {
	svc := newTestConfluenceSettingsService(t, testHTTPClient(http.StatusServiceUnavailable, "unavailable"))
	_, err := svc.fetchSettingsFromConfluence(context.Background())
	if err == nil {
		t.Fatalf("expected non-200 error")
	}
}

func TestConfluenceSettingsServiceFetchReturnsErrorForBadJSON(t *testing.T) {
	svc := newTestConfluenceSettingsService(t, testHTTPClient(http.StatusOK, `{"body":{"storage":{"value":"not-json"}}}`))
	_, err := svc.fetchSettingsFromConfluence(context.Background())
	if err == nil {
		t.Fatalf("expected bad settings JSON error")
	}
}

func TestBadgeDBServiceConcurrentSaveBadge(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc := NewBadgeDBService("BadgeDBService", "Global", "", "test")
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("start badgedb service: %v", err)
	}
	defer svc.Stop(context.Background())

	const total = 50
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := svc.SaveBadge(ctx, model.Badge{
				ID:          fmt.Sprintf("badge-%d", i),
				Name:        "Concurrent Badge",
				Description: "Saved concurrently",
				UserID:      "u1",
				AwardedAt:   time.Now(),
				Type:        "debug",
			})
			if err != nil {
				t.Errorf("save badge %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	metrics := svc.GetMetrics(ctx)
	if metrics["db_entries"] != total {
		t.Fatalf("db_entries = %v, want %d", metrics["db_entries"], total)
	}
}

func TestWebSocketServiceReconnectsAfterConnectionDrops(t *testing.T) {
	var connectionCount atomic.Int32
	secondConnection := make(chan struct{})
	upgrader := websocket.Upgrader{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		count := connectionCount.Add(1)
		if count == 1 {
			_ = conn.Close()
			return
		}
		close(secondConnection)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	svc := NewWebSocketService(WebSocketInputServiceName, "WorkflowEngine", WebSocketConfig{
		ServerURL:         httpToWS(server.URL),
		Path:              "/ws",
		ReconnectInterval: 10 * time.Millisecond,
	}, "test")
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("start websocket service: %v", err)
	}
	defer svc.Stop(context.Background())

	select {
	case <-secondConnection:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for reconnect")
	}
}

func newTestConfluenceSettingsService(t *testing.T, client *http.Client) *ConfluenceSettingsService {
	t.Helper()

	return NewConfluenceSettingsService(
		"ConfluenceSettingsService",
		"WorkflowEngine",
		ConfluenceSettingsConfig{
			PageID:          "settings-page-1",
			RefreshInterval: time.Hour,
			APIEndpoint:     "http://confluence.test",
		},
		"test",
		client,
	)
}

func TestConfluenceSettingsServiceFetchParsesSettings(t *testing.T) {
	settings := map[string]interface{}{
		"rules": []map[string]interface{}{
			{
				"event_type":       "AAA",
				"pattern":          ".*",
				"channel_id":       "test-channel",
				"message_template": "Event {{.Content}}",
				"enabled":          true,
			},
		},
	}
	settingsJSON, err := json.Marshal(settings)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	svc := newTestConfluenceSettingsService(t, testHTTPClient(http.StatusOK, mustConfluencePageJSON(t, string(settingsJSON))))
	got, err := svc.fetchSettingsFromConfluence(context.Background())
	if err != nil {
		t.Fatalf("fetch settings: %v", err)
	}
	if len(got) != 1 || got[0].EventType != "AAA" {
		t.Fatalf("settings = %+v, want AAA rule", got)
	}
}

func httpToWS(rawURL string) string {
	return "ws" + rawURL[len("http"):]
}

func TestServiceExplicitStateTransitions(t *testing.T) {
	ctx := context.Background()

	cf := newTestConfluenceSettingsService(t, testHTTPClient(http.StatusServiceUnavailable, "down"))
	if cf.SyncState() != SettingsSyncCold {
		t.Fatalf("initial confluence sync state = %s, want cold", cf.SyncState())
	}
	if err := cf.Start(ctx); err != nil {
		t.Fatalf("start confluence: %v", err)
	}
	if cf.SyncState() != SettingsSyncCold {
		t.Fatalf("failed-initial-fetch sync state = %s, want cold", cf.SyncState())
	}
	_ = cf.Stop(ctx)

	ws := NewWebSocketService(WebSocketInputServiceName, "WorkflowEngine", WebSocketConfig{
		ServerURL:         "ws://127.0.0.1:1",
		Path:              "/ws",
		ReconnectInterval: 50 * time.Millisecond,
	}, "test")
	if ws.ConnectionState() != WSStateDisconnected {
		t.Fatalf("initial ws state = %s, want disconnected", ws.ConnectionState())
	}
}

func TestWebSocketServiceStopSendsNormalCloseFrame(t *testing.T) {
	upgrader := websocket.Upgrader{}
	closeErr := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer connection.Close()
		_, _, err = connection.ReadMessage()
		closeErr <- err
	}))
	defer server.Close()

	svc := NewWebSocketService("ws", "wf", WebSocketConfig{
		ServerURL:         "ws" + strings.TrimPrefix(server.URL, "http"),
		ReconnectInterval: time.Hour,
	}, "test")
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for svc.ConnectionState() != WSStateConnected {
		if time.Now().After(deadline) {
			t.Fatalf("WebSocket service did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := svc.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}

	select {
	case err := <-closeErr:
		if !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
			t.Fatalf("server read error = %v, want normal closure (1000)", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("server did not observe the connection closing")
	}
}
