package abi

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	gethmath "github.com/ethereum/go-ethereum/common/math"
)

// Loader caches ABI files on disk and exposes helpers for encoding calldata.
type Loader struct {
	baseDir string
	cache   map[string]*abi.ABI
}

// NewLoader builds an ABI loader rooted at baseDir.
func NewLoader(baseDir string) *Loader {
	if baseDir == "" {
		baseDir = "."
	}
	return &Loader{
		baseDir: baseDir,
		cache:   make(map[string]*abi.ABI),
	}
}

// Load returns a parsed ABI from disk, caching repeated lookups.
func (l *Loader) Load(path string) (*abi.ABI, error) {
	if path == "" {
		return nil, fmt.Errorf("abi path is empty")
	}
	key := path
	if ab, ok := l.cache[key]; ok {
		return ab, nil
	}
	finalPath := path
	if !filepath.IsAbs(path) {
		finalPath = filepath.Join(l.baseDir, path)
	}
	data, err := os.ReadFile(filepath.Clean(finalPath))
	if err != nil {
		return nil, fmt.Errorf("read abi file: %w", err)
	}
	parsed, err := abi.JSON(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parse abi %s: %w", path, err)
	}
	l.cache[key] = &parsed
	return &parsed, nil
}

// BuildCalldata encodes the given method call using JSON arguments.
func BuildCalldata(contractABI *abi.ABI, methodName string, rawArgs []interface{}) ([]byte, *abi.Method, []interface{}, error) {
	if contractABI == nil {
		return nil, nil, nil, fmt.Errorf("nil ABI")
	}
	method, ok := contractABI.Methods[methodName]
	if !ok {
		return nil, nil, nil, fmt.Errorf("method %q not found in ABI", methodName)
	}
	if len(rawArgs) != len(method.Inputs) {
		return nil, nil, nil, fmt.Errorf("expected %d args for %s, got %d", len(method.Inputs), methodName, len(rawArgs))
	}
	converted := make([]interface{}, len(rawArgs))
	for i, arg := range method.Inputs {
		val, err := convertArgument(rawArgs[i], arg.Type)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("arg %d (%s): %w", i, arg.Name, err)
		}
		converted[i] = val
	}
	data, err := contractABI.Pack(methodName, converted...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pack calldata: %w", err)
	}
	return data, &method, converted, nil
}

func convertArgument(value interface{}, typ abi.Type) (interface{}, error) {
	switch typ.T {
	case abi.AddressTy:
		str, err := asString(value)
		if err != nil {
			return nil, err
		}
		if !common.IsHexAddress(str) {
			return nil, fmt.Errorf("invalid address %q", str)
		}
		return common.HexToAddress(str), nil
	case abi.BoolTy:
		return asBool(value)
	case abi.StringTy:
		return asString(value)
	case abi.BytesTy:
		return parseBytes(value)
	case abi.FixedBytesTy:
		b, err := parseBytes(value)
		if err != nil {
			return nil, err
		}
		if len(b) != typ.Size {
			return nil, fmt.Errorf("expected %d bytes, got %d", typ.Size, len(b))
		}
		arr := reflect.New(reflect.ArrayOf(typ.Size, reflect.TypeOf(byte(0)))).Elem()
		reflect.Copy(arr, reflect.ValueOf(b))
		return arr.Interface(), nil
	case abi.UintTy, abi.IntTy:
		return parseBigInt(value, typ)
	case abi.SliceTy, abi.ArrayTy:
		elemType := typ.Elem
		if elemType == nil {
			return nil, fmt.Errorf("type %s missing element definition", typ.String())
		}
		items, ok := value.([]interface{})
		if !ok {
			if arr, err := toInterfaceSlice(value); err == nil {
				items = arr
			} else {
				return nil, fmt.Errorf("expected array for type %s", typ.String())
			}
		}
		result := make([]interface{}, len(items))
		for i, item := range items {
			elem, err := convertArgument(item, *elemType)
			if err != nil {
				return nil, fmt.Errorf("index %d: %w", i, err)
			}
			result[i] = elem
		}
		if typ.T == abi.ArrayTy {
			if len(result) != typ.Size {
				return nil, fmt.Errorf("expected %d array elements, got %d", typ.Size, len(result))
			}
			arr := reflect.New(reflect.ArrayOf(typ.Size, reflect.TypeOf(result[0]))).Elem()
			for i, elem := range result {
				arr.Index(i).Set(reflect.ValueOf(elem))
			}
			return arr.Interface(), nil
		}
		return result, nil
	case abi.TupleTy:
		return convertTuple(value, typ)
	default:
		return nil, fmt.Errorf("unsupported abi type %s", typ.String())
	}
}

func convertTuple(value interface{}, typ abi.Type) (interface{}, error) {
	items, err := toInterfaceSlice(value)
	if err != nil {
		asMap, mapErr := toStringMap(value)
		if mapErr != nil {
			return nil, fmt.Errorf("tuple must be array or object: %v / %v", err, mapErr)
		}
		items = make([]interface{}, len(typ.TupleElems))
		for i := range typ.TupleElems {
			name := ""
			if len(typ.TupleRawNames) > i {
				name = typ.TupleRawNames[i]
			}
			raw, ok := asMap[name]
			if !ok {
				return nil, fmt.Errorf("tuple missing field %s", name)
			}
			items[i] = raw
		}
	}
	if len(items) != len(typ.TupleElems) {
		return nil, fmt.Errorf("expected %d tuple entries, got %d", len(typ.TupleElems), len(items))
	}
	result := make([]interface{}, len(items))
	for i, item := range items {
		val, err := convertArgument(item, *typ.TupleElems[i])
		if err != nil {
			return nil, fmt.Errorf("tuple entry %d: %w", i, err)
		}
		result[i] = val
	}
	return result, nil
}

func asString(value interface{}) (string, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case json.Number:
		return v.String(), nil
	case fmt.Stringer:
		return v.String(), nil
	default:
		return "", fmt.Errorf("expected string, got %T", value)
	}
}

func asBool(value interface{}) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case string:
		switch strings.ToLower(v) {
		case "true", "1":
			return true, nil
		case "false", "0":
			return false, nil
		default:
			return false, fmt.Errorf("invalid bool string %q", v)
		}
	default:
		return false, fmt.Errorf("expected bool, got %T", value)
	}
}

func parseBytes(value interface{}) ([]byte, error) {
	switch v := value.(type) {
	case []byte:
		return v, nil
	case string:
		if strings.HasPrefix(v, "0x") || strings.HasPrefix(v, "0X") {
			return hexutil.Decode(v)
		}
		return hex.DecodeString(v)
	case []interface{}:
		out := make([]byte, len(v))
		for i, item := range v {
			num, err := toInt(item)
			if err != nil {
				return nil, fmt.Errorf("byte %d: %w", i, err)
			}
			out[i] = byte(num)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected hex string or byte array, got %T", value)
	}
}

func parseBigInt(value interface{}, typ abi.Type) (interface{}, error) {
	intVal, err := convertToBigInt(value)
	if err != nil {
		return nil, err
	}
	if typ.T == abi.UintTy && intVal.Sign() < 0 {
		return nil, fmt.Errorf("uint cannot be negative")
	}
	if typ.T == abi.IntTy {
		return intVal, nil
	}
	return gethmath.U256(intVal), nil
}

func convertToBigInt(value interface{}) (*big.Int, error) {
	switch v := value.(type) {
	case *big.Int:
		return new(big.Int).Set(v), nil
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return big.NewInt(i), nil
		}
		str := v.String()
		if strings.HasPrefix(str, "0x") || strings.HasPrefix(str, "0X") {
			bytes, err := hexutil.Decode(str)
			if err != nil {
				return nil, err
			}
			return new(big.Int).SetBytes(bytes), nil
		}
		out, ok := new(big.Int).SetString(str, 10)
		if !ok {
			return nil, fmt.Errorf("invalid number %s", str)
		}
		return out, nil
	case string:
		if strings.HasPrefix(v, "0x") || strings.HasPrefix(v, "0X") {
			bytes, err := hexutil.Decode(v)
			if err != nil {
				return nil, err
			}
			return new(big.Int).SetBytes(bytes), nil
		}
		out, ok := new(big.Int).SetString(v, 10)
		if !ok {
			return nil, fmt.Errorf("invalid number %s", v)
		}
		return out, nil
	case float64:
		if v != float64(int64(v)) {
			return nil, fmt.Errorf("float must be integral for big.Int conversion")
		}
		return big.NewInt(int64(v)), nil
	case int, int8, int16, int32, int64:
		return big.NewInt(reflect.ValueOf(v).Int()), nil
	case uint, uint8, uint16, uint32, uint64:
		return new(big.Int).SetUint64(reflect.ValueOf(v).Uint()), nil
	default:
		return nil, fmt.Errorf("cannot convert %T to big.Int", value)
	}
}

func toInt(value interface{}) (int64, error) {
	switch v := value.(type) {
	case int:
		return int64(v), nil
	case int64:
		return v, nil
	case float64:
		if v != float64(int64(v)) {
			return 0, fmt.Errorf("float not integral")
		}
		return int64(v), nil
	case json.Number:
		return v.Int64()
	case string:
		out, err := strconv.ParseInt(v, 0, 64)
		if err != nil {
			return 0, err
		}
		return out, nil
	default:
		return 0, fmt.Errorf("cannot convert %T to int", value)
	}
}

func toInterfaceSlice(value interface{}) ([]interface{}, error) {
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return nil, fmt.Errorf("value is not slice")
	}
	out := make([]interface{}, v.Len())
	for i := 0; i < v.Len(); i++ {
		out[i] = v.Index(i).Interface()
	}
	return out, nil
}

func toStringMap(value interface{}) (map[string]interface{}, error) {
	switch v := value.(type) {
	case map[string]interface{}:
		return v, nil
	case json.RawMessage:
		var tmp map[string]interface{}
		if err := json.Unmarshal(v, &tmp); err != nil {
			return nil, err
		}
		return tmp, nil
	default:
		return nil, fmt.Errorf("not an object")
	}
}
