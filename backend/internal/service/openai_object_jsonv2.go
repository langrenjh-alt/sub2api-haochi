//go:build goexperiment.jsonv2

package service

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
)

// Decode directly from an owned request slice, without growing a second
// stream buffer. DefaultOptionsV1 retains encoding/json's map, string and
// duplicate-name semantics. UseNumber must also apply in nested interfaces.
var openAINumberOptions = jsonv2.JoinOptions(json.DefaultOptionsV1(),
	jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(dec *jsontext.Decoder, dst *any) error {
		if dec.PeekKind() != '0' {
			return errors.ErrUnsupported
		}
		raw, err := dec.ReadValue()
		if err != nil {
			return err
		}
		*dst = json.Number(string(raw))
		return nil
	})))

func decodeLargeOpenAIObject(data []byte) (map[string]any, bool) {
	var obj map[string]any
	if err := jsonv2.Unmarshal(data, &obj, openAINumberOptions); err != nil {
		return nil, false
	}
	return obj, true
}
