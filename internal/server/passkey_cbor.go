package server

// Minimal CBOR reader/writer for the two structures passkey.go needs:
// the WebAuthn attestationObject (text keys) and a COSE_Key (integer
// keys). The router keeps its dependency list stable, so this is a
// small, self-contained codec covering the major types WebAuthn uses
// (uint, negative int, bytes, text, arrays, maps, booleans, nil) —
// not a general CBOR implementation (indefinitely-length encoded
// items and floats are refused, which no WebAuthn credential uses).

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

// cborDecode decodes exactly one CBOR item and rejects trailing bytes.
func cborDecode(data []byte) (any, error) {
	v, n, err := cborDecodeOne(data)
	if err != nil {
		return nil, err
	}
	if n != len(data) {
		return nil, fmt.Errorf("cbor: %d trailing bytes", len(data)-n)
	}
	return v, nil
}

func cborDecodeOne(data []byte) (any, int, error) {
	if len(data) == 0 {
		return nil, 0, io.ErrUnexpectedEOF
	}
	initial := data[0]
	major := initial >> 5
	ai := int(initial & 0x1f)
	arg, next, err := cborReadArgument(data, 1, ai)
	if err != nil {
		return nil, 0, err
	}
	switch major {
	case 0: // uint
		if arg > math.MaxInt64 {
			return nil, next, fmt.Errorf("cbor: integer out of range")
		}
		return int64(arg), next, nil
	case 1: // negative int
		if arg > uint64(math.MaxInt64) {
			return nil, next, fmt.Errorf("cbor: integer out of range")
		}
		v := -1 - int64(arg)
		if v > math.MaxInt64 {
			return nil, next, fmt.Errorf("cbor: integer out of range")
		}
		return v, next, nil
	case 2: // byte string
		if arg > uint64(len(data)-next) {
			return nil, 0, io.ErrUnexpectedEOF
		}
		start := next
		return append([]byte(nil), data[start:start+int(arg)]...), next + int(arg), nil
	case 3: // text string
		if arg > uint64(len(data)-next) {
			return nil, 0, io.ErrUnexpectedEOF
		}
		start := next
		return string(data[start : start+int(arg)]), next + int(arg), nil
	case 4: // array
		// Every element costs at least one byte, so a declared length
		// larger than the remaining input can never be satisfied.
		// Refuse it BEFORE allocating: without this bound a few
		// attacker-controlled bytes can ask for an exabyte-sized
		// allocation (make([]any, 0, arg) with a huge arg), which
		// OOMs the process instead of returning an error.
		if arg > uint64(len(data)-next) {
			return nil, 0, io.ErrUnexpectedEOF
		}
		out := make([]any, 0, arg)
		pos := next
		for i := uint64(0); i < arg; i++ {
			v, n, err := cborDecodeOne(data[pos:])
			if err != nil {
				return nil, 0, err
			}
			out = append(out, v)
			pos += n
		}
		return out, pos, nil
	case 5: // map
		// Every key/value pair costs at least two bytes, so the same
		// bound applies with a divisor of two.
		if arg > uint64(len(data)-next)/2 {
			return nil, 0, io.ErrUnexpectedEOF
		}
		keys := make([]any, 0, arg)
		values := make([]any, 0, arg)
		pos := next
		for i := uint64(0); i < arg; i++ {
			k, n, err := cborDecodeOne(data[pos:])
			if err != nil {
				return nil, 0, err
			}
			pos += n
			v, n, err := cborDecodeOne(data[pos:])
			if err != nil {
				return nil, 0, err
			}
			pos += n
			keys = append(keys, k)
			values = append(values, v)
		}
		return cborMapFromPairs(keys, values), pos, nil
	case 7:
		switch ai {
		case 20:
			return false, next, nil
		case 21:
			return true, next, nil
		case 22:
			return nil, next, nil
		case 25: // float16 — not used by WebAuthn
			return nil, next, fmt.Errorf("cbor: float16 is not supported")
		case 26: // float32
			if len(data)-next < 4 {
				return nil, 0, io.ErrUnexpectedEOF
			}
			return float64(binary.BigEndian.Uint32(data[next : next+4])), next + 4, nil
		case 27: // float64
			if len(data)-next < 8 {
				return nil, 0, io.ErrUnexpectedEOF
			}
			bits := binary.BigEndian.Uint64(data[next : next+8])
			fl := math.Float64frombits(bits)
			if fl == math.Trunc(fl) && math.Abs(fl) <= math.MaxInt64 {
				return int64(fl), next + 8, nil
			}
			return fl, next + 8, nil
		case 31:
			return nil, next, fmt.Errorf("cbor: indefinite-length items are not supported")
		default:
			return nil, next, fmt.Errorf("cbor: unsupported simple value %d", ai)
		}
	}
	return nil, 0, fmt.Errorf("cbor: unsupported major type %d", major)
}

// cborMapFromPairs builds the typed map the rest of the package
// expects: int keys (COSE_Key) or string keys (attestationObject).
// A map with mixed key types is refused by the caller (the sentinel
// has no usable entries).
func cborMapFromPairs(keys []any, values []any) any {
	intKeys := true
	strKeys := true
	for _, k := range keys {
		switch k.(type) {
		case int64:
		case string:
			intKeys = false
		default:
			intKeys = false
			strKeys = false
		}
		if !intKeys && !strKeys {
			break
		}
	}
	switch {
	case intKeys:
		m := make(map[int64]any, len(keys))
		for i, k := range keys {
			m[k.(int64)] = values[i]
		}
		return m
	case strKeys:
		m := make(map[string]any, len(keys))
		for i, k := range keys {
			m[k.(string)] = values[i]
		}
		return m
	}
	return map[string]any{"__cbor_mixed_keys__": true}
}

func cborReadArgument(data []byte, offset, ai int) (uint64, int, error) {
	switch {
	case ai < 24:
		return uint64(ai), offset, nil
	case ai == 24:
		if offset+1 > len(data) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return uint64(data[offset]), offset + 1, nil
	case ai == 25:
		if offset+2 > len(data) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return uint64(binary.BigEndian.Uint16(data[offset : offset+2])), offset + 2, nil
	case ai == 26:
		if offset+4 > len(data) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return uint64(binary.BigEndian.Uint32(data[offset : offset+4])), offset + 4, nil
	case ai == 27:
		if offset+8 > len(data) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return binary.BigEndian.Uint64(data[offset : offset+8]), offset + 8, nil
	default:
		return 0, offset, fmt.Errorf("cbor: unsupported additional info %d", ai)
	}
}

// cborEncode writes the CBOR encoding of the supported values. The
// server uses it to build attestation objects in tests and to read
// COSE keys in production; map keys must all be int64 or all strings.
func cborEncode(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := cborEncodeValue(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func cborEncodeValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteByte(0xf6)
	case bool:
		if x {
			buf.WriteByte(0xf5)
		} else {
			buf.WriteByte(0xf4)
		}
	case int:
		if x >= 0 {
			return cborEncodeUint(buf, uint64(x))
		}
		// CBOR major 1 (negative ints): arg = -1-x, header 0x20.
		return cborEncodeNegativeInt(buf, uint64(-1-x))
	case int64:
		if x >= 0 {
			return cborEncodeUint(buf, uint64(x))
		}
		return cborEncodeNegativeInt(buf, uint64(-1-x))
	case uint64:
		return cborEncodeUint(buf, x)
	case string:
		return cborEncodeText(buf, []byte(x))
	case []byte:
		return cborEncodeBytes(buf, x)
	case []any:
		buf.WriteByte(0x80 | cborAdditionalInfo(uint64(len(x))))
		for _, item := range x {
			if err := cborEncodeValue(buf, item); err != nil {
				return err
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		// Deterministic order keeps test diffs readable; encoding order
		// is semantically irrelevant to CBOR maps.
		for i := 1; i < len(keys); i++ {
			for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
				keys[j], keys[j-1] = keys[j-1], keys[j]
			}
		}
		buf.WriteByte(0xa0 | cborAdditionalInfo(uint64(len(keys))))
		for _, k := range keys {
			if err := cborEncodeText(buf, []byte(k)); err != nil {
				return err
			}
			if err := cborEncodeValue(buf, x[k]); err != nil {
				return err
			}
		}
	case map[int64]any:
		keys := make([]int64, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		for i := 1; i < len(keys); i++ {
			for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
				keys[j], keys[j-1] = keys[j-1], keys[j]
			}
		}
		buf.WriteByte(0xa0 | cborAdditionalInfo(uint64(len(keys))))
		for _, k := range keys {
			if err := cborEncodeValue(buf, k); err != nil {
				return err
			}
			if err := cborEncodeValue(buf, x[k]); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("cbor: cannot encode %T", v)
	}
	return nil
}

// cborEncodeHeader writes a CBOR header byte (major type + additional info)
// for a value whose content follows the header. arg < 24 fits in the header
// byte itself; larger values use additional-info encoding (0x18/19/1a/1b).
func cborEncodeHeader(buf *bytes.Buffer, major byte, arg uint64) error {
	switch {
	case arg < 24:
		buf.WriteByte(major | byte(arg))
	case arg < 256:
		buf.WriteByte(major | 24)
		buf.WriteByte(uint8(arg))
	case arg < 65536:
		buf.WriteByte(major | 25)
		var tmp [2]byte
		binary.BigEndian.PutUint16(tmp[:], uint16(arg))
		buf.Write(tmp[:])
	case arg < 1<<32:
		buf.WriteByte(major | 26)
		var tmp [4]byte
		binary.BigEndian.PutUint32(tmp[:], uint32(arg))
		buf.Write(tmp[:])
	default:
		buf.WriteByte(major | 27)
		var tmp [8]byte
		binary.BigEndian.PutUint64(tmp[:], arg)
		buf.Write(tmp[:])
	}
	return nil
}

func cborEncodeUint(buf *bytes.Buffer, v uint64) error {
	return cborEncodeHeader(buf, 0x00, v)
}

// cborEncodeNegativeInt encodes a CBOR major-1 value: -1-arg, header 0x20.
func cborEncodeNegativeInt(buf *bytes.Buffer, arg uint64) error {
	switch {
	case arg < 24:
		buf.WriteByte(0x20 | uint8(arg))
	case arg < 256:
		buf.WriteByte(0x38)
		buf.WriteByte(uint8(arg))
	case arg < 65536:
		buf.WriteByte(0x39)
		var tmp [2]byte
		binary.BigEndian.PutUint16(tmp[:], uint16(arg))
		buf.Write(tmp[:])
	case arg < 1<<32:
		buf.WriteByte(0x3a)
		var tmp [4]byte
		binary.BigEndian.PutUint32(tmp[:], uint32(arg))
		buf.Write(tmp[:])
	default:
		buf.WriteByte(0x3b)
		var tmp [8]byte
		binary.BigEndian.PutUint64(tmp[:], arg)
		buf.Write(tmp[:])
	}
	return nil
}

func cborAdditionalInfo(v uint64) byte {
	switch {
	case v < 24:
		return byte(v)
	case v < 1<<8:
		return 24
	case v < 1<<16:
		return 25
	case v < 1<<32:
		return 26
	default:
		return 27
	}
}

func cborEncodeBytes(buf *bytes.Buffer, v []byte) error {
	if err := cborEncodeHeader(buf, 0x40, uint64(len(v))); err != nil {
		return err
	}
	buf.Write(v)
	return nil
}
func cborEncodeText(buf *bytes.Buffer, v []byte) error {
	if err := cborEncodeHeader(buf, 0x60, uint64(len(v))); err != nil {
		return err
	}
	buf.Write(v)
	return nil
}
