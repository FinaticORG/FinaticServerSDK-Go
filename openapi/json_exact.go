// Hand-written (not generated).

package openapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// unmarshalExact is json.Unmarshal that keeps every JSON number's digits: a number decoded into an
// interface{} (webhook and realtime event data, untyped rows, additionalProperties, metadata) is a
// json.Number holding the exact text, never a float64 (COV15-04). Typed fields decode as before
// (Decimal reads the text). scripts/post_generate.sh routes every generated decode through it.
func unmarshalExact(data []byte, v interface{}) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("finatic: invalid JSON: unexpected data after the top-level value")
	}
	return nil
}

// UnmarshalExact is unmarshalExact for the root finatic package (webhook and realtime event decoding). Not part
// of the public surface: scripts/gen_root_aliases.py does not re-export it.
func UnmarshalExact(data []byte, v interface{}) error { return unmarshalExact(data, v) }
