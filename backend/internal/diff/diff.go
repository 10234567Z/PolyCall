package diff

import (
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strings"
	"time"

	"polycall/internal/provider"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

const (
	StatusSuccess = "success"
	StatusError   = "error"
)

// DecodedValue represents one ABI output with metadata.
type DecodedValue struct {
	Name  string      `json:"name"`
	Type  string      `json:"type"`
	Value interface{} `json:"value"`
}

// ProviderOutcome summarises execution data for one provider.
type ProviderOutcome struct {
	Name         string             `json:"name"`
	ChainID      int64              `json:"chainId"`
	Status       string             `json:"status"`
	ResultHex    string             `json:"result,omitempty"`
	Decoded      []DecodedValue     `json:"decoded,omitempty"`
	Error        *provider.RPCError `json:"error,omitempty"`
	RevertReason string             `json:"revertReason,omitempty"`
	DurationMS   int64              `json:"durationMs"`
}

// MajoritySummary tracks which result most providers agreed on.
type MajoritySummary struct {
	Key       string   `json:"key"`
	Count     int      `json:"count"`
	Providers []string `json:"providers"`
}

// RunReport is the JSON payload returned to clients.
type RunReport struct {
	RunID      string            `json:"runId"`
	Target     string            `json:"target"`
	Method     string            `json:"method"`
	BlockTag   string            `json:"blockTag"`
	Calldata   string            `json:"calldata"`
	StartedAt  time.Time         `json:"startedAt"`
	Completed  time.Time         `json:"completedAt"`
	Providers  []ProviderOutcome `json:"providers"`
	Majority   MajoritySummary   `json:"majority"`
	AllAgree   bool              `json:"allAgree"`
	ReportFile string            `json:"reportFile,omitempty"`
}

// NewDecodedValues converts ABI decoded outputs to JSON-friendly structures.
func NewDecodedValues(outputs abi.Arguments, values []interface{}) []DecodedValue {
	if len(values) == 0 || len(outputs) != len(values) {
		return nil
	}
	result := make([]DecodedValue, len(values))
	for i, arg := range outputs {
		result[i] = DecodedValue{
			Name:  arg.Name,
			Type:  arg.Type.String(),
			Value: normalizeValue(values[i]),
		}
	}
	return result
}

// DetermineMajority groups providers by their canonical outcome.
func DetermineMajority(outcomes []ProviderOutcome) MajoritySummary {
	type entry struct {
		count int
		names []string
	}
	groups := make(map[string]*entry)
	for _, outcome := range outcomes {
		key := canonicalKey(outcome)
		if _, ok := groups[key]; !ok {
			groups[key] = &entry{}
		}
		groups[key].count++
		groups[key].names = append(groups[key].names, outcome.Name)
	}

	var selectedKey string
	best := &entry{}
	for key, e := range groups {
		if e.count > best.count {
			best = e
			selectedKey = key
		}
	}
	sort.Strings(best.names)
	return MajoritySummary{
		Key:       selectedKey,
		Count:     best.count,
		Providers: best.names,
	}
}

func canonicalKey(outcome ProviderOutcome) string {
	if outcome.Status == StatusError {
		var builder strings.Builder
		builder.WriteString("error:")
		if outcome.Error != nil {
			builder.WriteString(fmt.Sprintf("%d:%s", outcome.Error.Code, outcome.Error.Message))
			if len(outcome.Error.Data) > 0 {
				builder.WriteString(":" + string(outcome.Error.Data))
			}
		} else {
			builder.WriteString(outcome.RevertReason)
		}
		return builder.String()
	}
	return strings.ToLower(outcome.ResultHex)
}

func normalizeValue(value interface{}) interface{} {
	switch v := value.(type) {
	case nil:
		return nil
	case string, bool, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, float32, float64:
		return v
	case *big.Int:
		if v == nil {
			return nil
		}
		return v.String()
	case common.Address:
		return v.Hex()
	case common.Hash:
		return v.Hex()
	case []byte:
		return hexutil.Encode(v)
	}

	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		length := rv.Len()
		out := make([]interface{}, length)
		for i := 0; i < length; i++ {
			out[i] = normalizeValue(rv.Index(i).Interface())
		}
		return out
	case reflect.Struct:
		if rv.Type().PkgPath() == "math/big" && rv.Type().Name() == "Int" {
			if bi, ok := value.(big.Int); ok {
				return bi.String()
			}
		}
		fallthrough
	default:
		return fmt.Sprint(value)
	}
}
