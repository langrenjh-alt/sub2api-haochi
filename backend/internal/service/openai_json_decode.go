package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

func decodeOpenAIJSONUseNumber(data []byte, dst any) error {
	// Only a fresh untyped object can take the direct path. Typed
	// destinations and prepopulated maps retain their merge semantics.
	if len(data) >= openAILargeBodyMin {
		if ptr, ok := dst.(*map[string]any); ok && ptr != nil && *ptr == nil {
			if obj, ok := decodeLargeOpenAIObject(data); ok {
				*ptr = obj
				return nil
			}
		}
	}
	// Preserve the original errors for malformed/trailing JSON.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values are not allowed")
		}
		return err
	}
	return nil
}
