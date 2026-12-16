package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestEndToEndOrdersServer(t *testing.T) {
	ordersDir, err := filepath.Abs("../../examples/orders")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compile(ordersDir); err != nil {
		t.Fatalf("Compile examples/orders failed: %v", err)
	}

	binPath := filepath.Join(t.TempDir(), "orders-e2e")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./internal/gen/cmd/server")
	buildCmd.Dir = ordersDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build examples/orders failed: %v\n%s", err, string(out))
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	base := "http://" + addr

	cmd := exec.Command(binPath)
	cmd.Dir = ordersDir
	cmd.Env = append(os.Environ(), "WELSIP_ADDR="+addr)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})

	client := &http.Client{Timeout: 2 * time.Second}
	ready := false
	for i := 0; i < 40; i++ {
		if resp, err := client.Get(base + "/_welsip/live"); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("orders server did not become live in time")
	}

	// 1. /_welsip/ready -> 200
	respReady, err := client.Get(base + "/_welsip/ready")
	if err != nil || respReady.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /_welsip/ready, got err=%v resp=%v", err, respReady)
	}
	_ = respReady.Body.Close()

	// 2. REST POST /api/v1/orders -> 201 + X-Request-ID + computed total
	createPayload := `{"user_id":"u-1","items":[{"sku":"A1","qty":2,"price":500},{"sku":"B2","qty":1,"price":300}]}`
	respCreate, err := client.Post(base+"/api/v1/orders", "application/json", strings.NewReader(createPayload))
	if err != nil {
		t.Fatal(err)
	}
	createBody, _ := io.ReadAll(respCreate.Body)
	_ = respCreate.Body.Close()
	if respCreate.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on POST /api/v1/orders, got %d: %s", respCreate.StatusCode, string(createBody))
	}
	if respCreate.Header.Get("X-Request-ID") == "" {
		t.Fatal("expected X-Request-ID response header")
	}
	var createRes struct {
		OrderID string `json:"order_id"`
		Total   int64  `json:"total"`
	}
	if err := json.Unmarshal(createBody, &createRes); err != nil || createRes.OrderID == "" || createRes.Total != 1400 {
		t.Fatalf("unexpected create response: %s", string(createBody))
	}

	// 3. REST GET /api/v1/orders/{id} twice (cache miss then hit)
	for i := 0; i < 2; i++ {
		r, err := client.Get(base + "/api/v1/orders/" + createRes.OrderID)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("GET order attempt %d failed: err=%v resp=%v", i, err, r)
		}
		_ = r.Body.Close()
	}

	// 4. REST GET /api/v1/orders/nonexistent -> 404 ErrOrderNotFound
	r404, err := client.Get(base + "/api/v1/orders/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	b404, _ := io.ReadAll(r404.Body)
	_ = r404.Body.Close()
	if r404.StatusCode != http.StatusNotFound || !strings.Contains(string(b404), "ErrOrderNotFound") {
		t.Fatalf("expected 404 ErrOrderNotFound, got %d: %s", r404.StatusCode, string(b404))
	}

	// 5. RPC POST /rpc/orders.v1.OrdersService/CreateOrder -> 200
	rpcCreate, err := client.Post(base+"/rpc/orders.v1.OrdersService/CreateOrder", "application/json", bytes.NewBufferString(createPayload))
	if err != nil {
		t.Fatal(err)
	}
	rpcCreateBody, _ := io.ReadAll(rpcCreate.Body)
	_ = rpcCreate.Body.Close()
	if rpcCreate.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on RPC CreateOrder, got %d: %s", rpcCreate.StatusCode, string(rpcCreateBody))
	}
	var rpcRes struct {
		OrderID string `json:"order_id"`
		Total   int64  `json:"total"`
	}
	if err := json.Unmarshal(rpcCreateBody, &rpcRes); err != nil || rpcRes.OrderID == "" || rpcRes.Total != 1400 {
		t.Fatalf("unexpected RPC CreateOrder response: %s", string(rpcCreateBody))
	}

	// 6. RPC POST /rpc/orders.v1.OrdersService/GetOrder -> 200
	rpcGet, err := client.Post(base+"/rpc/orders.v1.OrdersService/GetOrder", "application/json",
		strings.NewReader(fmt.Sprintf(`{"id":%q}`, rpcRes.OrderID)))
	if err != nil || rpcGet.StatusCode != http.StatusOK {
		t.Fatalf("RPC GetOrder failed: err=%v resp=%v", err, rpcGet)
	}
	_ = rpcGet.Body.Close()

	// 7. Prometheus /metrics -> 200 with HTTP + cache counters
	rMet, err := client.Get(base + "/metrics")
	if err != nil || rMet.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics failed: err=%v resp=%v", err, rMet)
	}
	metBody, _ := io.ReadAll(rMet.Body)
	_ = rMet.Body.Close()
	metStr := string(metBody)
	if !strings.Contains(metStr, "welsip_http_requests_total") || !strings.Contains(metStr, "welsip_cache_requests_total") {
		t.Fatalf("expected HTTP & cache metrics in /metrics:\n%s", metStr)
	}

	// 8. Graceful SIGTERM shutdown
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("expected clean SIGTERM exit, got %v", err)
	}
}
