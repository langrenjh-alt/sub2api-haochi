//go:build !goexperiment.jsonv2

package service

func decodeLargeOpenAIObject([]byte) (map[string]any, bool) { return nil, false }
