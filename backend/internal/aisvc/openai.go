package aisvc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
)

// OpenAI: Images API (generations without references, edits with them) and
// the Responses API for prompt improvement.
type openAI struct {
	hc   *http.Client
	base string // default API base, e.g. https://api.openai.com/v1

	mu      sync.Mutex
	refused map[string]bool // "model:setting" the API has refused: not sent again until restart
}

func (o *openAI) Name() string { return "openai" }

func (o *openAI) url(c Credentials, path string) string {
	b := strings.TrimRight(c.BaseURL, "/")
	if b == "" {
		b = o.base
	}
	return b + path
}

func (o *openAI) auth(req *http.Request, c Credentials) {
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	if c.OrgID != "" {
		req.Header.Set("OpenAI-Organization", c.OrgID)
	}
}

func (o *openAI) Models(ctx context.Context, c Credentials) (Models, error) {
	req, err := jsonRequest(http.MethodGet, o.url(c, "/models"), nil)
	if err != nil {
		return Models{}, err
	}
	o.auth(req, c)
	var res struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := doJSON(ctx, o.hc, req, &res); err != nil {
		return Models{}, err
	}
	var m Models
	for _, d := range res.Data {
		id := d.ID
		switch {
		case strings.HasPrefix(id, "gpt-image") || strings.HasPrefix(id, "chatgpt-image"):
			m.Image = append(m.Image, id)
		case strings.HasPrefix(id, "gpt-") && !containsAny(id, "image", "audio", "realtime", "transcribe", "tts", "search", "embedding", "instruct", "codex", "cyber"):
			m.Text = append(m.Text, id)
		}
	}
	m.Image = sortModels(m.Image, "gpt-image-2.5-sunburst", "gpt-image-2.5-flare", "gpt-image-2")
	m.Text = sortModels(m.Text, "gpt-6-luna", "gpt-6.1-terra", "gpt-6.1-sol", "gpt-6-astra", "gpt-5.6-luna", "gpt-5.6-terra", "gpt-5.6-sol")
	return m, nil
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

func (o *openAI) Improve(ctx context.Context, c Credentials, model, system, user string) (Improved, error) {
	body := map[string]any{
		"model":        model,
		"instructions": system,
		"input":        user,
		"text": map[string]any{"format": map[string]any{
			"type": "json_schema", "name": "improved_prompt", "strict": true,
			"schema": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"prompt", "added"},
				"properties": map[string]any{
					"prompt": map[string]any{"type": "string"},
					"added":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		}},
	}
	req, err := jsonRequest(http.MethodPost, o.url(c, "/responses"), body)
	if err != nil {
		return Improved{}, err
	}
	o.auth(req, c)
	var res struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Type    string `json:"type"`
			Content []struct {
				Type    string `json:"type"`
				Text    string `json:"text"`
				Refusal string `json:"refusal"`
			} `json:"content"`
		} `json:"output"`
		Usage openAIUsage `json:"usage"`
	}
	if err := doJSON(ctx, o.hc, req, &res); err != nil {
		return Improved{}, err
	}
	addUsage(ctx, res.Usage.usage())
	text := res.OutputText
	for _, out := range res.Output {
		for _, ct := range out.Content {
			if ct.Type == "output_text" && text == "" {
				text = ct.Text
			}
			if ct.Type == "refusal" && ct.Refusal != "" {
				return Improved{}, &ProviderError{Status: 422, Message: "Model rad etdi: " + ct.Refusal}
			}
		}
	}
	return parseImproved(text)
}

func (o *openAI) Ask(ctx context.Context, c Credentials, model, system, user string, images []Ref, name string, schema map[string]any) (json.RawMessage, error) {
	content := []map[string]any{{"type": "input_text", "text": user}}
	for _, im := range images {
		content = append(content, map[string]any{"type": "input_image", "image_url": "data:" + im.Mime + ";base64," + base64.StdEncoding.EncodeToString(im.Data)})
	}
	body := map[string]any{
		"model": model, "instructions": system,
		"input": []map[string]any{{"role": "user", "content": content}},
		"text":  map[string]any{"format": map[string]any{"type": "json_schema", "name": name, "strict": true, "schema": schema}},
	}
	req, err := jsonRequest(http.MethodPost, o.url(c, "/responses"), body)
	if err != nil {
		return nil, err
	}
	o.auth(req, c)
	var res struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Type    string `json:"type"`
				Text    string `json:"text"`
				Refusal string `json:"refusal"`
			} `json:"content"`
		} `json:"output"`
		Usage openAIUsage `json:"usage"`
	}
	if err := doJSON(ctx, o.hc, req, &res); err != nil {
		return nil, err
	}
	addUsage(ctx, res.Usage.usage())
	text := res.OutputText
	for _, out := range res.Output {
		for _, ct := range out.Content {
			if ct.Type == "output_text" && text == "" {
				text = ct.Text
			}
			if ct.Type == "refusal" && ct.Refusal != "" {
				return nil, &ProviderError{Status: 422, Message: "Model rad etdi: " + ct.Refusal}
			}
		}
	}
	if strings.TrimSpace(text) == "" {
		return nil, &ProviderError{Status: 502, Message: "Matn modeli javob qaytarmadi"}
	}
	return cleanJSON(text), nil
}

func parseImproved(text string) (Improved, error) {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(strings.TrimSuffix(strings.TrimPrefix(text, "```json"), "```"), "```")
	var out Improved
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &out); err != nil || strings.TrimSpace(out.Prompt) == "" {
		return Improved{}, &ProviderError{Status: 502, Message: "Matn modeli kutilgan javobni qaytarmadi"}
	}
	if out.Added == nil {
		out.Added = []string{}
	}
	return out, nil
}

// openAISize maps the wanted size to one the model accepts. GPT Image 2.x
// takes arbitrary sizes (multiples of 16); older models only three presets.
func openAISize(model string, w, h int) string {
	if strings.HasPrefix(model, "gpt-image-1") || strings.HasPrefix(model, "chatgpt-image") {
		switch aspectClosest(w, h, []string{"1:1", "3:2", "2:3"}) {
		case "3:2":
			return "1536x1024"
		case "2:3":
			return "1024x1536"
		}
		return "1024x1024"
	}
	const maxEdge, maxPixels = 3840, 3840 * 2160
	fw, fh := float64(w), float64(h)
	scale := 1.0
	if m := max(fw, fh); m > maxEdge {
		scale = maxEdge / m
	}
	if px := fw * fh * scale * scale; px > maxPixels {
		scale *= sqrt(maxPixels / px)
	}
	r16 := func(v float64) int { n := int(v+15) / 16 * 16; return max(n, 256) }
	return fmt.Sprintf("%dx%d", r16(fw*scale), r16(fh*scale))
}

// newImageGen reports whether the model belongs to GPT Image 2.5 or later:
// those take quality xhigh / max and the complexity parameter.
func newImageGen(model string) bool {
	if strings.HasPrefix(model, "gpt-image-1") || strings.HasPrefix(model, "chatgpt-image") {
		return false
	}
	return model != "gpt-image-2" && !strings.HasPrefix(model, "gpt-image-2-")
}

// openAIQuality maps the wanted quality to one the model accepts.
func openAIQuality(model, q string) string {
	if (q == "xhigh" || q == "max") && !newImageGen(model) {
		return "high"
	}
	return q
}

// downgrade drops the optional setting a 400 answer complains about, so an
// account or model without it still gets its picture. It returns the name of
// the dropped setting, "" when there is nothing to drop.
func downgrade(job *ImageJob, msg string) string {
	m := strings.ToLower(msg)
	switch {
	case job.Complexity != "" && strings.Contains(m, "complexity"):
		job.Complexity = ""
		return "complexity"
	case (job.Quality == "xhigh" || job.Quality == "max") && strings.Contains(m, "quality"):
		job.Quality = "high"
		return "quality"
	case job.OutputFormat != "" && (strings.Contains(m, "output_format") || strings.Contains(m, "output_compression")):
		job.OutputFormat = ""
		return "output_format"
	case job.Background != "" && strings.Contains(m, "background"):
		what := "background=" + job.Background // remembered per value: «opaque» refused must not drop «transparent»
		job.Background = ""                    // a master is then cut out by colour instead of by its alpha channel
		return what
	case len(job.Mask) > 0 && strings.Contains(m, "mask"):
		job.Mask = nil // the service composites the result itself; the mask only guides the model
		return "mask"
	}
	return ""
}

// skipRefused removes the settings this model has already refused.
func (o *openAI) skipRefused(job *ImageJob) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.refused[job.Model+":complexity"] {
		job.Complexity = ""
	}
	if o.refused[job.Model+":quality"] && (job.Quality == "xhigh" || job.Quality == "max") {
		job.Quality = "high"
	}
	if o.refused[job.Model+":output_format"] {
		job.OutputFormat = ""
	}
	if job.Background != "" && o.refused[job.Model+":background="+job.Background] {
		job.Background = ""
	}
	if o.refused[job.Model+":mask"] {
		job.Mask = nil
	}
}

func (o *openAI) Images(ctx context.Context, c Credentials, job ImageJob) ([][]byte, error) {
	job.Quality = openAIQuality(job.Model, job.Quality)
	if !newImageGen(job.Model) {
		job.Complexity = ""
	}
	o.skipRefused(&job)
	for attempt := 0; ; attempt++ {
		out, err := o.images(ctx, c, job)
		var pe *ProviderError
		if err != nil && attempt < 5 && errors.As(err, &pe) && pe.Status == http.StatusBadRequest {
			if what := downgrade(&job, pe.Message); what != "" {
				o.mu.Lock()
				if o.refused == nil {
					o.refused = map[string]bool{}
				}
				o.refused[job.Model+":"+what] = true
				o.mu.Unlock()
				continue
			}
		}
		return out, err
	}
}

func (o *openAI) images(ctx context.Context, c Credentials, job ImageJob) ([][]byte, error) {
	size := openAISize(job.Model, job.W, job.H)
	format := job.OutputFormat
	if format == "" {
		format = "png"
	}
	fields := map[string]string{"model": job.Model, "prompt": job.Prompt, "n": strconv.Itoa(job.N), "size": size,
		"quality": job.Quality, "output_format": format, "moderation": job.Moderation}
	if format == "jpeg" {
		fields["output_compression"] = "95"
	}
	if job.Complexity != "" {
		fields["complexity"] = job.Complexity
	}
	if job.Background != "" {
		fields["background"] = job.Background
	}
	var req *http.Request
	var err error
	if len(job.Refs) == 0 {
		body := map[string]any{}
		for k, v := range fields {
			body[k] = v
		}
		body["n"] = job.N
		if v, ok := fields["output_compression"]; ok {
			body["output_compression"], _ = strconv.Atoi(v)
		}
		req, err = jsonRequest(http.MethodPost, o.url(c, "/images/generations"), body)
	} else {
		req, err = o.editRequest(c, job, fields)
	}
	if err != nil {
		return nil, err
	}
	o.auth(req, c)
	var res struct {
		Data []struct {
			B64 string `json:"b64_json"`
		} `json:"data"`
		Usage openAIUsage `json:"usage"`
	}
	if err := doJSON(ctx, o.hc, req, &res); err != nil {
		return nil, err
	}
	addUsage(ctx, res.Usage.usage())
	out := make([][]byte, 0, len(res.Data))
	for _, d := range res.Data {
		b, err := base64.StdEncoding.DecodeString(d.B64)
		if err != nil {
			return nil, &ProviderError{Status: 502, Message: "Rasmni o‘qib bo‘lmadi"}
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil, &ProviderError{Status: 502, Message: "Provayder rasm qaytarmadi"}
	}
	return out, nil
}

func (o *openAI) editRequest(c Credentials, job ImageJob, fields map[string]string) (*http.Request, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	file := func(field, name, mime string, data []byte) error {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, name))
		h.Set("Content-Type", mime)
		part, err := mw.CreatePart(h)
		if err != nil {
			return err
		}
		_, err = part.Write(data)
		return err
	}
	for i, r := range job.Refs {
		if err := file("image[]", fmt.Sprintf("ref%d%s", i, extFor(r.Mime)), r.Mime, r.Data); err != nil {
			return nil, err
		}
	}
	if len(job.Mask) > 0 { // applies to the first image; transparent = editable
		if err := file("mask", "mask.png", "image/png", job.Mask); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, o.url(c, "/images/edits"), &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, nil
}

func extFor(mime string) string {
	switch mime {
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	}
	return ".png"
}
