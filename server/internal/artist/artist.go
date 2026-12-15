// Package artist turns a short description ("a sunset over the sea") into
// pixel art for the board, by asking Claude for a grid of tile colors.
package artist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/cardboardbox-io/clatterbox/server/internal/board"
)

// Model is the Claude model used to draw.
const Model = "claude-opus-5-5"

// Picture is a generated drawing.
type Picture struct {
	Title string   `json:"title"`
	Rows  []string `json:"rows"` // exactly rows x cols, palette codes or '.'
}

// Artist generates pictures. It is safe for concurrent use.
type Artist struct {
	// KeyFile holds an API key saved from the admin page. If it doesn't
	// exist, the SDK's default credentials are used (ANTHROPIC_API_KEY, or a
	// profile from `ant auth login` for the user flipboardd runs as).
	KeyFile string
	// Options are extra client options (tests point BaseURL at a fake server).
	Options []option.RequestOption

	mu sync.Mutex
}

// HasSavedKey reports whether a key was saved from the admin page.
func (a *Artist) HasSavedKey() bool {
	st, err := os.Stat(a.KeyFile)
	return err == nil && st.Size() > 0
}

// EnvKey reports whether ANTHROPIC_API_KEY is set for the server.
func EnvKey() bool { return os.Getenv("ANTHROPIC_API_KEY") != "" }

// SaveKey stores (or with "" removes) the API key, readable only by the server's user.
func (a *Artist) SaveKey(key string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	key = strings.TrimSpace(key)
	if key == "" {
		err := os.Remove(a.KeyFile)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(key) > 500 || strings.ContainsAny(key, " \n\r\t") {
		return errors.New("that doesn't look like an API key")
	}
	if err := os.MkdirAll(filepath.Dir(a.KeyFile), 0o755); err != nil {
		return err
	}
	return os.WriteFile(a.KeyFile, []byte(key), 0o600)
}

func (a *Artist) client() anthropic.Client {
	opts := append([]option.RequestOption{}, a.Options...)
	if raw, err := os.ReadFile(a.KeyFile); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		opts = append(opts, option.WithAPIKey(strings.TrimSpace(string(raw))))
	}
	return anthropic.NewClient(opts...)
}

const systemPrompt = `You design pixel art for a split-flap display board. Each tile of the board is one pixel and shows a single solid color, or stays empty (black).

Color codes:
R red, O orange, Y yellow, G green, T teal, B blue, N navy, V violet, P pink, W white, K brown, A gray, . empty (black background)

The board is tiny, so make the subject instantly recognizable at this resolution: a bold, centered silhouette, a few colors with strong contrast, and plenty of empty tiles around it. Prefer the iconic version of the subject (a heart, a sun over waves, a flag) over detail that won't survive the low resolution. Never spell out words with tiles.

Respond with a short title for the picture and the grid: exactly the requested number of rows, each exactly the requested number of characters, using only the codes above.`

var schema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"title": map[string]any{"type": "string", "description": "Short title, at most 40 characters"},
		"rows": map[string]any{
			"type":        "array",
			"description": "One string per board row, top to bottom, each one character per tile",
			"items":       map[string]any{"type": "string"},
		},
	},
	"required":             []string{"title", "rows"},
	"additionalProperties": false,
}

// Draw generates a cols x rows picture of description.
func (a *Artist) Draw(ctx context.Context, description string, cols, rows int) (Picture, error) {
	description = strings.TrimSpace(description)
	if description == "" {
		return Picture{}, errors.New("describe what to draw")
	}
	if len(description) > 500 {
		return Picture{}, errors.New("description too long (500 characters max)")
	}
	prompt := fmt.Sprintf("Board size: %d columns x %d rows.\n\nDraw: %s", cols, rows, description)
	client := a.client()
	resp, err := client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     Model,
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: systemPrompt}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(prompt))},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortMedium,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
		// If a request is declined by a safety classifier, let the API retry it on a fallback model.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
	})
	if err != nil {
		return Picture{}, explain(err)
	}
	switch resp.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return Picture{}, errors.New("Claude declined to draw that; try a different description")
	case anthropic.BetaStopReasonMaxTokens:
		return Picture{}, errors.New("the drawing was cut off; try again")
	}
	var text strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var pic Picture
	if err := json.Unmarshal([]byte(text.String()), &pic); err != nil {
		return Picture{}, fmt.Errorf("unexpected reply from Claude: %v", err)
	}
	return Normalize(pic, cols, rows), nil
}

// Normalize forces a picture to exactly cols x rows of valid codes.
func Normalize(p Picture, cols, rows int) Picture {
	out := make([]string, rows)
	for r := range out {
		line := ""
		if r < len(p.Rows) {
			line = strings.ReplaceAll(p.Rows[r], " ", ".")
		}
		if len(line) > cols {
			line = line[:cols]
		}
		out[r] = line + strings.Repeat(".", cols-len(line))
	}
	p.Rows = board.NormalizePicture(out)
	p.Title = strings.TrimSpace(p.Title)
	if len(p.Title) > 60 {
		p.Title = p.Title[:60]
	}
	return p
}

func explain(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 401, 403:
			return errors.New("the Anthropic API rejected the credentials: add an API key in the admin page, or run `ant auth login` as the user flipboardd runs as")
		case 429:
			return errors.New("rate limited by the Anthropic API; try again in a minute")
		case 529, 500, 502, 503:
			return errors.New("the Anthropic API is busy; try again shortly")
		}
		return fmt.Errorf("Anthropic API error %d", apiErr.StatusCode)
	}
	if strings.Contains(err.Error(), "credentials") || strings.Contains(err.Error(), "API key") {
		return errors.New("no Anthropic credentials: add an API key in the admin page, or run `ant auth login` as the user flipboardd runs as")
	}
	return err
}
