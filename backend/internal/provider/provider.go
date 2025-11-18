package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"polycall/internal/config"

	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Client wraps a single RPC endpoint.
type Client struct {
	cfg        config.ProviderConfig
	httpClient *http.Client
}

// Config returns the underlying provider configuration.
func (c *Client) Config() config.ProviderConfig {
	return c.cfg
}

// CallPayload is the marshalled eth_call request.
type CallPayload struct {
	To       string
	Data     string
	BlockTag string
}

// RPCError represents the error object returned by JSON-RPC providers.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// CallResult contains transport metadata for a provider call.
type CallResult struct {
	ProviderName string
	ChainID      int64
	ResultHex    string
	RevertReason string
	Error        *RPCError
	StartedAt    time.Time
	Duration     time.Duration
}

// NewClient builds a provider client with sane HTTP defaults.
func NewClient(cfg config.ProviderConfig) *Client {
	return &Client{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: cfg.Timeout(),
		},
	}
}

// EthCall performs an eth_call RPC against the provider.
func (c *Client) EthCall(ctx context.Context, payload CallPayload) (CallResult, error) {
	start := time.Now()
	body := rpcRequest{
		JSONRPC: "2.0",
		ID:      start.UnixNano(),
		Method:  "eth_call",
		Params: []interface{}{
			map[string]string{
				"to":   payload.To,
				"data": payload.Data,
			},
			defaultBlockTag(payload.BlockTag),
		},
	}

	buf, err := json.Marshal(body)
	if err != nil {
		return CallResult{}, fmt.Errorf("marshal rpc request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Endpoint, bytes.NewReader(buf))
	if err != nil {
		return CallResult{}, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range c.cfg.Headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return CallResult{}, fmt.Errorf("rpc request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return CallResult{}, fmt.Errorf("read rpc response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return CallResult{}, fmt.Errorf("rpc HTTP %d: %s", resp.StatusCode, string(respBytes))
	}

	var rpcResp rpcResponse
	if err := json.Unmarshal(respBytes, &rpcResp); err != nil {
		return CallResult{}, fmt.Errorf("decode rpc response: %w", err)
	}

	result := CallResult{
		ProviderName: c.cfg.Name,
		ChainID:      c.cfg.ChainID,
		ResultHex:    rpcResp.Result,
		Error:        rpcResp.Error,
		StartedAt:    start,
		Duration:     time.Since(start),
	}

	if rpcResp.Error != nil {
		result.RevertReason = parseRevertReason(rpcResp.Error.Data)
		return result, nil
	}

	result.RevertReason = decodeRevertReasonHex(rpcResp.Result)
	return result, nil
}

type rpcRequest struct {
	JSONRPC string        `json:"jsonrpc"`
	Method  string        `json:"method"`
	Params  []interface{} `json:"params"`
	ID      int64         `json:"id"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	Result  string    `json:"result"`
	Error   *RPCError `json:"error"`
	ID      int64     `json:"id"`
}

func defaultBlockTag(tag string) string {
	if strings.TrimSpace(tag) == "" {
		return "latest"
	}
	return tag
}

func parseRevertReason(data json.RawMessage) string {
	if len(data) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) == 0 || trimmed == "null" {
		return ""
	}
	if trimmed[0] == '"' {
		var asString string
		if err := json.Unmarshal(data, &asString); err == nil {
			return decodeRevertReasonHex(asString)
		}
		return ""
	}
	// Sometimes clients embed the revert payload under a "data" field.
	var nested map[string]interface{}
	if err := json.Unmarshal(data, &nested); err != nil {
		return ""
	}
	if payload, ok := nested["data"]; ok {
		if str, ok := payload.(string); ok {
			return decodeRevertReasonHex(str)
		}
	}
	if msg, ok := nested["message"]; ok {
		if str, ok := msg.(string); ok {
			return str
		}
	}
	return ""
}

func decodeRevertReasonHex(hexData string) string {
	if len(hexData) == 0 {
		return ""
	}
	data, err := hexutil.Decode(hexData)
	if err != nil || len(data) < 4 {
		return ""
	}
	// Error(string) selector 0x08c379a0
	if len(data) < 4+32+32 {
		return ""
	}
	offset := 4
	if len(data) < offset+32 {
		return ""
	}
	lengthBytes := data[offset+32 : offset+64]
	strLen := new(big.Int).SetBytes(lengthBytes).Int64()
	if strLen <= 0 {
		return ""
	}
	start := offset + 64
	if int64(len(data)) < int64(start)+strLen {
		return ""
	}
	reasonBytes := data[start : start+int(strLen)]
	return strings.TrimSpace(string(reasonBytes))
}
