package executor

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	abipkg "polycall/internal/abi"
	"polycall/internal/diff"
	"polycall/internal/provider"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// RunRequest describes a deterministic execution job.
type RunRequest struct {
	Target      string            `json:"target"`
	ABIFile     string            `json:"abi"`
	Method      string            `json:"method"`
	Args        []json.RawMessage `json:"args"`
	BlockTag    string            `json:"blockTag"`
	Providers   []string          `json:"providers"`
	ReportName  string            `json:"reportName"`
	Metadata    map[string]string `json:"metadata"`
	CalldataHex string            `json:"calldata,omitempty"` // optional fallback for raw execution
}

// Executor ties together ABI loading, provider fans-out, and diffing.
type Executor struct {
	registry      *provider.Registry
	loader        *abipkg.Loader
	reportDir     string
	globalTimeout time.Duration
}

// New creates an executor.
func New(registry *provider.Registry, loader *abipkg.Loader, reportDir string, globalTimeout time.Duration) *Executor {
	return &Executor{
		registry:      registry,
		loader:        loader,
		reportDir:     reportDir,
		globalTimeout: globalTimeout,
	}
}

// Run executes the request and returns a report.
func (e *Executor) Run(ctx context.Context, req RunRequest) (*diff.RunReport, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	clients, err := e.registry.Clients(req.Providers)
	if err != nil {
		return nil, err
	}
	if len(clients) == 0 {
		return nil, errors.New("no providers available")
	}

	var (
		calldata []byte
		method   *abi.Method
	)

	if len(req.CalldataHex) > 0 {
		data, err := hexutil.Decode(req.CalldataHex)
		if err != nil {
			return nil, fmt.Errorf("invalid calldata hex: %w", err)
		}
		calldata = data
	} else {
		contractABI, err := e.loader.Load(req.ABIFile)
		if err != nil {
			return nil, err
		}

		rawArgs, err := decodeArgs(req.Args)
		if err != nil {
			return nil, err
		}
		calldata, method, _, err = abipkg.BuildCalldata(contractABI, req.Method, rawArgs)
		if err != nil {
			return nil, err
		}
	}

	targetAddr := common.HexToAddress(req.Target)
	blockTag := strings.TrimSpace(req.BlockTag)
	if blockTag == "" {
		blockTag = "latest"
	}

	runCtx := ctx
	cancel := func() {}
	if e.globalTimeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, e.globalTimeout)
	}
	defer cancel()

	calldataHex := hexutil.Encode(calldata)
	start := time.Now()
	results := make([]diff.ProviderOutcome, len(clients))
	errs := make([]error, len(clients))

	var wg sync.WaitGroup
	for i, cl := range clients {
		wg.Add(1)
		go func(idx int, client *provider.Client) {
			defer wg.Done()
			callResult, callErr := client.EthCall(runCtx, provider.CallPayload{
				To:       targetAddr.Hex(),
				Data:     calldataHex,
				BlockTag: blockTag,
			})
			if callErr != nil {
				errs[idx] = callErr
				results[idx] = diff.ProviderOutcome{
					Name:       client.Config().Name,
					ChainID:    client.Config().ChainID,
					Status:     diff.StatusError,
					Error:      &provider.RPCError{Message: callErr.Error()},
					DurationMS: 0,
				}
				return
			}
			outcome := convertCallResult(callResult, method)
			results[idx] = outcome
		}(i, cl)
	}

	wg.Wait()

	var combinedErr error
	for _, e := range errs {
		if e != nil {
			combinedErr = errors.Join(combinedErr, e)
		}
	}

	report := &diff.RunReport{
		RunID:     newRunID(),
		Target:    targetAddr.Hex(),
		Method:    req.Method,
		BlockTag:  blockTag,
		Calldata:  calldataHex,
		StartedAt: start,
		Completed: time.Now(),
		Providers: results,
	}
	majority := diff.DetermineMajority(results)
	report.Majority = majority
	report.AllAgree = majority.Count == len(results) && len(results) > 0

	if e.reportDir != "" {
		if path, err := e.persistReport(report, req.ReportName); err == nil {
			report.ReportFile = path
		} else {
			combinedErr = errors.Join(combinedErr, err)
		}
	}

	if combinedErr != nil {
		return report, combinedErr
	}
	return report, nil
}

func (r RunRequest) Validate() error {
	if strings.TrimSpace(r.Target) == "" {
		return errors.New("target address is required")
	}
	if !common.IsHexAddress(r.Target) {
		return fmt.Errorf("invalid target address %q", r.Target)
	}
	if len(r.CalldataHex) == 0 {
		if strings.TrimSpace(r.ABIFile) == "" {
			return errors.New("abi path is required")
		}
		if strings.TrimSpace(r.Method) == "" {
			return errors.New("method name is required")
		}
	}
	return nil
}

func decodeArgs(rawArgs []json.RawMessage) ([]interface{}, error) {
	if len(rawArgs) == 0 {
		return []interface{}{}, nil
	}
	decoded := make([]interface{}, len(rawArgs))
	for i, arg := range rawArgs {
		value, err := decodeJSON(arg)
		if err != nil {
			return nil, fmt.Errorf("arg %d: %w", i, err)
		}
		decoded[i] = value
	}
	return decoded, nil
}

func decodeJSON(data []byte) (interface{}, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out interface{}
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func convertCallResult(result provider.CallResult, method *abi.Method) diff.ProviderOutcome {
	outcome := diff.ProviderOutcome{
		Name:         result.ProviderName,
		ChainID:      result.ChainID,
		ResultHex:    strings.ToLower(result.ResultHex),
		Error:        result.Error,
		RevertReason: result.RevertReason,
		DurationMS:   result.Duration.Milliseconds(),
		Status:       diff.StatusSuccess,
	}
	if result.Error != nil {
		outcome.Status = diff.StatusError
		return outcome
	}
	if method == nil || len(method.Outputs) == 0 || len(result.ResultHex) == 0 {
		return outcome
	}
	bytes, err := hexutil.Decode(result.ResultHex)
	if err != nil {
		outcome.Status = diff.StatusError
		outcome.Error = &provider.RPCError{
			Message: fmt.Sprintf("decode result: %v", err),
		}
		return outcome
	}
	values, err := method.Outputs.Unpack(bytes)
	if err != nil {
		outcome.Status = diff.StatusError
		outcome.Error = &provider.RPCError{
			Message: fmt.Sprintf("decode outputs: %v", err),
		}
		return outcome
	}
	outcome.Decoded = diff.NewDecodedValues(method.Outputs, values)
	return outcome
}

func (e *Executor) persistReport(report *diff.RunReport, nameOverride string) (string, error) {
	if e.reportDir == "" {
		return "", nil
	}
	if err := os.MkdirAll(e.reportDir, 0o755); err != nil {
		return "", fmt.Errorf("create report dir: %w", err)
	}
	filename := fmt.Sprintf("%s.json", report.RunID)
	if strings.TrimSpace(nameOverride) != "" {
		clean := sanitizeName(nameOverride)
		if clean != "" {
			filename = fmt.Sprintf("%s.json", clean)
		}
	}
	path := filepath.Join(e.reportDir, filename)
	payload, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal report: %w", err)
	}
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		return "", fmt.Errorf("write report: %w", err)
	}
	return path, nil
}

func newRunID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, string(filepath.Separator), "_")
	name = strings.Trim(name, ".")
	return name
}
