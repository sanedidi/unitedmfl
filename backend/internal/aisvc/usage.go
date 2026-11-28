package aisvc

import (
	"context"
	"sync"
)

// Usage counts provider tokens of one operation (all its calls together).
// Providers report it per call; nothing is estimated.
type Usage struct {
	Calls  int `json:"calls"`         // provider calls made
	Input  int `json:"input_tokens"`  // text + image input
	Output int `json:"output_tokens"` // image or text output
	Total  int `json:"total_tokens"`
	Text   int `json:"text_tokens"`  // text part of the input, when the provider splits it
	Image  int `json:"image_tokens"` // image part of the input
}

type usageKey struct{}

type usageBox struct {
	mu sync.Mutex
	u  Usage
}

// withUsage returns a context that collects the token usage of every provider call made with it.
func withUsage(ctx context.Context) (context.Context, func() Usage) {
	b := &usageBox{}
	return context.WithValue(ctx, usageKey{}, b), func() Usage {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.u
	}
}

// addUsage records one provider call (a call without usage data still counts as a call).
func addUsage(ctx context.Context, u Usage) {
	b, _ := ctx.Value(usageKey{}).(*usageBox)
	if b == nil {
		return
	}
	if u.Total == 0 {
		u.Total = u.Input + u.Output
	}
	b.mu.Lock()
	b.u.Calls++
	b.u.Input += u.Input
	b.u.Output += u.Output
	b.u.Total += u.Total
	b.u.Text += u.Text
	b.u.Image += u.Image
	b.mu.Unlock()
}

// openAIUsage is the usage object of the Images and Responses APIs.
type openAIUsage struct {
	Input   int `json:"input_tokens"`
	Output  int `json:"output_tokens"`
	Total   int `json:"total_tokens"`
	Details struct {
		Text  int `json:"text_tokens"`
		Image int `json:"image_tokens"`
	} `json:"input_tokens_details"`
}

func (u openAIUsage) usage() Usage {
	return Usage{Input: u.Input, Output: u.Output, Total: u.Total, Text: u.Details.Text, Image: u.Details.Image}
}
