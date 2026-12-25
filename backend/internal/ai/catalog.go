package ai

import (
	"slices"
	"strings"
)

// Spec describes a provider the user can choose.
type Spec struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Local        bool   `json:"local"`
	NeedsKey     bool   `json:"needsKey"`
	BaseURL      string `json:"baseUrl"`
	DefaultModel string `json:"defaultModel,omitempty"`
	KeyURL       string `json:"keyUrl,omitempty"`
	Setup        string `json:"setup"`

	jsonMode    bool
	temperature bool
	api         apiStyle
}

type apiStyle int

const (
	apiOpenAI apiStyle = iota
	apiAnthropic
	apiGemini
)

const (
	DefaultProvider      = "ollama"
	DefaultOllamaModel   = "qwen2.5-coder:7b"
	DefaultOllamaBaseURL = "http://localhost:11434/v1"
	DefaultGeminiModel   = "gemini-3.8-flash"
	DefaultGroqModel     = "openai/gpt-oss-120b"
	DefaultGroqBaseURL   = "https://api.groq.com/openai/v1"
	geminiAPIBaseURL     = "https://generativelanguage.googleapis.com/v1beta"
	anthropicAPIBaseURL  = "https://api.anthropic.com/v1"
)

// catalog is ordered for display. A blank default model means the user picks from the live list.
var catalog = []Spec{
	{ID: "ollama", Label: "Ollama", Local: true, BaseURL: DefaultOllamaBaseURL, DefaultModel: DefaultOllamaModel,
		Setup: "Install Ollama, then run: ollama pull " + DefaultOllamaModel, jsonMode: true, temperature: true},
	{ID: "lmstudio", Label: "LM Studio", Local: true, BaseURL: "http://localhost:1234/v1",
		Setup: "Load a model in LM Studio and start its local server.", temperature: true},
	{ID: "llamacpp", Label: "llama.cpp", Local: true, BaseURL: "http://localhost:8081/v1",
		Setup: "Run: llama-server -m model.gguf --port 8081", temperature: true},
	{ID: "vllm", Label: "vLLM", Local: true, BaseURL: "http://localhost:8000/v1",
		Setup: "Run: vllm serve <model>", temperature: true},
	{ID: "custom", Label: "Other OpenAI-compatible server", Local: true, BaseURL: "http://localhost:8000/v1",
		Setup: "Enter the address of any server that speaks the OpenAI chat API. A key is optional."},
	{ID: "openai", Label: "OpenAI", NeedsKey: true, BaseURL: "https://api.openai.com/v1",
		KeyURL: "https://platform.openai.com/api-keys", Setup: "Create an API key in the OpenAI dashboard.", jsonMode: true},
	{ID: "anthropic", Label: "Anthropic", NeedsKey: true, BaseURL: anthropicAPIBaseURL, DefaultModel: "claude-sonnet-5-6",
		KeyURL: "https://platform.claude.com/settings/keys", Setup: "Create an API key in the Claude Console.", api: apiAnthropic},
	{ID: "gemini", Label: "Google Gemini", NeedsKey: true, DefaultModel: DefaultGeminiModel,
		KeyURL: "https://aistudio.google.com/apikey", Setup: "Create an API key in Google AI Studio.", api: apiGemini},
	{ID: "groq", Label: "Groq", NeedsKey: true, BaseURL: DefaultGroqBaseURL, DefaultModel: DefaultGroqModel,
		KeyURL: "https://console.groq.com/keys", Setup: "Create an API key in the Groq console.", jsonMode: true, temperature: true},
	{ID: "openrouter", Label: "OpenRouter", NeedsKey: true, BaseURL: "https://openrouter.ai/api/v1",
		KeyURL: "https://openrouter.ai/keys", Setup: "One key for models from many vendors."},
	{ID: "mistral", Label: "Mistral", NeedsKey: true, BaseURL: "https://api.mistral.ai/v1",
		KeyURL: "https://console.mistral.ai/api-keys", Setup: "Create an API key in the Mistral console.", jsonMode: true, temperature: true},
	{ID: "deepseek", Label: "DeepSeek", NeedsKey: true, BaseURL: "https://api.deepseek.com/v1",
		KeyURL: "https://platform.deepseek.com/api_keys", Setup: "Create an API key in the DeepSeek platform.", jsonMode: true},
}

// Catalog lists every provider in display order.
func Catalog() []Spec { return slices.Clone(catalog) }

// FindSpec looks a provider up by id, ignoring case.
func FindSpec(id string) (Spec, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	i := slices.IndexFunc(catalog, func(s Spec) bool { return s.ID == id })
	if i < 0 {
		return Spec{}, false
	}
	return catalog[i], true
}

func init() {
	for _, spec := range catalog {
		switch spec.api {
		case apiAnthropic:
			Register(spec.ID, newAnthropicResolver)
		case apiGemini:
			Register(spec.ID, newGeminiResolver)
		default:
			Register(spec.ID, newChatResolver(spec))
		}
	}
}
