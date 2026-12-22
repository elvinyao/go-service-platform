package fakeapi

import (
	"errors"
	"fmt"
	"log"
	"sync"
)

// FakeAPIManager manages all fake API servers
type FakeAPIManager struct {
	confluence *FakeConfluenceServer
	websocket  *FakeWebSocketServer
	state      ServerState
	mu         sync.Mutex
}

// DefaultPorts for fake servers
const (
	DefaultConfluencePort = 8090
	DefaultWebSocketPort  = 8093
)

// NewFakeAPIManager creates a new manager with default ports
func NewFakeAPIManager() *FakeAPIManager {
	return &FakeAPIManager{
		confluence: NewFakeConfluenceServer(DefaultConfluencePort),
		websocket:  NewFakeWebSocketServer(DefaultWebSocketPort),
		state:      ServerStateStopped,
	}
}

// NewFakeAPIManagerWithPorts creates a manager with custom ports
func NewFakeAPIManagerWithPorts(confluencePort, wsPort int) *FakeAPIManager {
	return &FakeAPIManager{
		confluence: NewFakeConfluenceServer(confluencePort),
		websocket:  NewFakeWebSocketServer(wsPort),
		state:      ServerStateStopped,
	}
}

// State returns the current explicit lifecycle state of the manager.
func (m *FakeAPIManager) State() ServerState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// Start starts all fake API servers
func (m *FakeAPIManager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == ServerStateRunning {
		return nil
	}

	m.state = ServerStateStarting
	log.Println("Starting all fake API servers...")

	if err := m.confluence.Start(); err != nil {
		m.state = ServerStateStopped
		return fmt.Errorf("start fake Confluence server: %w", err)
	}

	if err := m.websocket.Start(); err != nil {
		errs := []error{fmt.Errorf("start fake WebSocket server: %w", err)}
		if cleanupErr := m.confluence.Stop(); cleanupErr != nil {
			errs = append(errs, fmt.Errorf("stop fake Confluence server after startup failure: %w", cleanupErr))
		}
		m.state = ServerStateStopped
		return errors.Join(errs...)
	}

	m.state = ServerStateRunning

	log.Println("All fake API servers started:")
	log.Printf("   Confluence API: http://localhost:%d", m.confluence.GetPort())
	log.Printf("   WebSocket: ws://localhost:%d/ws", m.websocket.GetPort())

	return nil
}

// Stop stops all fake API servers
func (m *FakeAPIManager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == ServerStateStopped {
		return nil
	}

	m.state = ServerStateStopping
	log.Println("Stopping all fake API servers...")

	var errs []error
	if err := m.websocket.Stop(); err != nil {
		errs = append(errs, fmt.Errorf("stop fake WebSocket server: %w", err))
	}
	if err := m.confluence.Stop(); err != nil {
		errs = append(errs, fmt.Errorf("stop fake Confluence server: %w", err))
	}

	m.state = ServerStateStopped
	log.Println("All fake API servers stopped")

	return errors.Join(errs...)
}

// GetConfluence returns the Confluence server
func (m *FakeAPIManager) GetConfluence() *FakeConfluenceServer {
	return m.confluence
}

// GetWebSocket returns the WebSocket server
func (m *FakeAPIManager) GetWebSocket() *FakeWebSocketServer {
	return m.websocket
}

// IsRunning returns whether servers are running
func (m *FakeAPIManager) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state == ServerStateRunning
}

// PrintEndpoints prints all available endpoints
func (m *FakeAPIManager) PrintEndpoints() {
	log.Println("\nAvailable Fake API Endpoints:")
	log.Println("")
	log.Println("Confluence API:")
	log.Printf("  GET  http://localhost:%d/rest/api/content/{pageId}", m.confluence.GetPort())
	log.Printf("  GET  http://localhost:%d/rest/api/space", m.confluence.GetPort())
	log.Printf("  GET  http://localhost:%d/health", m.confluence.GetPort())
	log.Println("")
	log.Println("WebSocket Test Server:")
	log.Printf("  WS   ws://localhost:%d/ws", m.websocket.GetPort())
	log.Printf("  POST http://localhost:%d/api/send (send test message)", m.websocket.GetPort())
	log.Printf("  GET  http://localhost:%d/api/messages (list received)", m.websocket.GetPort())
	log.Printf("  GET  http://localhost:%d/health", m.websocket.GetPort())
	log.Println("")
}
