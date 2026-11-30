package service

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

const (
	SettingKeyOpenAIEarlyStreamEnabled = "openai_early_stream_enabled"
	SettingKeyOpenAIEarlyStreamMode    = "openai_early_stream_mode"
	SettingKeyOpenAIEarlyStreamDelayMS = "openai_early_stream_delay_ms"
)

// Shared scheduling settings. Active HTTP ingress emits an outbound gateway
// acknowledgement; legacy service-only callers can release genuine preamble.
// Neither path creates model output or modifies upstream TTFT.
type openAIEarlyStreamConfig struct {
	Enabled bool
	Mode    string
	DelayMS int
}

func parseOpenAIEarlyStreamConfig(values map[string]string) openAIEarlyStreamConfig {
	delay, _ := strconv.Atoi(values[SettingKeyOpenAIEarlyStreamDelayMS])
	if delay < 1 || delay > 60000 {
		delay = 1000
	}
	mode := values[SettingKeyOpenAIEarlyStreamMode]
	if mode != "fixed" {
		mode = "random"
	}
	return openAIEarlyStreamConfig{values[SettingKeyOpenAIEarlyStreamEnabled] == "true", mode, delay}
}

func earlyStreamConfigFromSettings(s *SystemSettings) openAIEarlyStreamConfig {
	mode := s.OpenAIEarlyStreamMode
	if mode == "" {
		mode = "random"
	}
	delay := s.OpenAIEarlyStreamDelayMS
	if delay == 0 {
		delay = 1000
	}
	return openAIEarlyStreamConfig{s.OpenAIEarlyStreamEnabled, mode, delay}
}

func (c openAIEarlyStreamConfig) validate() error {
	if c.Mode != "random" && c.Mode != "fixed" {
		return fmt.Errorf("openai_early_stream_mode must be random or fixed")
	}
	if c.DelayMS < 1 || c.DelayMS > 60000 {
		return fmt.Errorf("openai_early_stream_delay_ms must be between 1 and 60000")
	}
	return nil
}

// Ten thousand equally probable slots exactly represent 95/3/1.9/0.1%.
func openAIEarlyStreamBucket(slot int) (int, int) {
	switch {
	case slot < 9500:
		return 1000, 4000
	case slot < 9800:
		return 4000, 7000
	case slot < 9990:
		return 7000, 10000
	default:
		return 10000, 12000
	}
}

type openAIEarlyStream struct {
	ctx                   context.Context
	timer                 *time.Timer
	ch                    <-chan time.Time
	due, eligible, urgent bool
}

func (s *OpenAIGatewayService) newEarlyStream(ctx context.Context, start time.Time) *openAIEarlyStream {
	if active, _ := ctx.Value(activeOpenAIStreamKey{}).(bool); active {
		return &openAIEarlyStream{ctx: ctx}
	}
	var cfg openAIEarlyStreamConfig
	if s != nil && s.settingService != nil {
		cfg = s.settingService.getGatewayForwardingSettingsCached(ctx).earlyStream
	} else if cached, ok := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings); ok && cached != nil && (cached.expiresAt == 0 || time.Now().UnixNano() < cached.expiresAt) {
		cfg = cached.earlyStream
	}
	if !cfg.Enabled {
		return &openAIEarlyStream{ctx: ctx}
	}
	delay := cfg.DelayMS
	if cfg.Mode != "fixed" {
		lo, hi := openAIEarlyStreamBucket(rand.IntN(10000))
		delay = lo + rand.IntN(hi-lo)
	}
	if delay <= 0 {
		delay = 1000
	}
	timer := time.NewTimer(time.Until(start.Add(time.Duration(delay) * time.Millisecond)))
	return &openAIEarlyStream{ctx: ctx, timer: timer, ch: timer.C}
}
func (e *openAIEarlyStream) enabled() bool { return e.timer != nil }
func (e *openAIEarlyStream) close() {
	if e.timer != nil {
		e.timer.Stop()
	}
}
func (e *openAIEarlyStream) tick() { e.due = true; e.ch = nil }
func (e *openAIEarlyStream) ready() bool {
	return e.enabled() && e.due && e.eligible && e.ctx.Err() == nil
}
func (e *openAIEarlyStream) observeResponses(payload, typ string) {
	// Only release complete, genuine item declarations. IDs, sequence numbers,
	// output indices and final output remain exactly those from upstream.
	if typ == "response.output_item.added" && gjson.Valid(payload) && gjson.Get(payload, "item.id").String() != "" {
		e.eligible = true
	}
	if openAIStreamEventTypeIsTerminal(typ) || typ == "error" {
		e.eligible = false
	}
}
func (e *openAIEarlyStream) observeChat(payload string) {
	if !e.enabled() {
		return
	}
	if strings.TrimSpace(payload) == "[DONE]" {
		e.urgent = true
		return
	}
	if !gjson.Valid(payload) {
		e.urgent = true
		return
	}
	d := newOpenAIChatSilentRefusalDetector(openAISilentRefusalMinRequestBodyBytes)
	d.ObservePayload([]byte(payload))
	if d.ShouldReleaseClientOutput() || gjson.Get(payload, "choices.0.finish_reason").String() != "" {
		e.urgent = true
	}
	if len(gjson.Get(payload, "choices").Array()) > 0 {
		e.eligible = true
	}
}
func (e *openAIEarlyStream) holdChat() bool { return e.enabled() && !e.due && !e.urgent }

type openAIEarlyScanner interface {
	Scan() bool
	Text() string
	Err() error
}
type earlyScanLine struct {
	text string
	err  error
}
type openAITimedScanner struct {
	source     openAIEarlyScanner
	early      *openAIEarlyStream
	onTimer    func()
	lines      chan earlyScanLine
	stop, done chan struct{}
	body       io.ReadCloser
	text       string
	err        error
}

// Only the request goroutine calls onTimer or writes the downstream response.
// Close joins the reader before caller-owned scanner buffers are returned.
func newOpenAITimedScanner(source openAIEarlyScanner, body io.ReadCloser, early *openAIEarlyStream, onTimer func()) *openAITimedScanner {
	s := &openAITimedScanner{source: source, early: early, onTimer: onTimer, body: body}
	if !early.enabled() {
		return s
	}
	s.lines = make(chan earlyScanLine)
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		defer close(s.lines)
		send := func(v earlyScanLine) bool {
			select {
			case s.lines <- v:
				return true
			case <-s.stop:
				return false
			case <-early.ctx.Done():
				return false
			}
		}
		for source.Scan() {
			if !send(earlyScanLine{text: source.Text()}) {
				return
			}
		}
		if err := source.Err(); err != nil {
			send(earlyScanLine{err: err})
		}
	}()
	return s
}
func (s *openAITimedScanner) Scan() bool {
	if s.lines == nil {
		return s.source.Scan()
	}
	for {
		select {
		case <-s.early.ctx.Done():
			s.err = s.early.ctx.Err()
			return false
		case <-s.early.ch:
			s.early.tick()
			s.onTimer()
		case v, ok := <-s.lines:
			if !ok {
				return false
			}
			s.text = v.text
			s.err = v.err
			return v.err == nil
		}
	}
}
func (s *openAITimedScanner) Text() string {
	if s.lines == nil {
		return s.source.Text()
	}
	return s.text
}
func (s *openAITimedScanner) Err() error {
	if s.lines == nil {
		return s.source.Err()
	}
	return s.err
}
func (s *openAITimedScanner) Close() {
	if s.lines != nil {
		close(s.stop)
		_ = s.body.Close()
		<-s.done
	}
	s.early.close()
}
