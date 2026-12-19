package known

// The endpoints of Bedrock.
const (
	// EndpointRuntime is where AWS wants new applications to go. Only this
	// one has cross-region profiles.
	EndpointRuntime = "runtime"

	// EndpointMantle is the older endpoint with OpenAI's addresses.
	EndpointMantle = "mantle"
)

const (
	longGPT   = 272_000
	longHaiku = 100_000
	longGrok  = 200_000
)

// Card is what AWS's model card says about a model.
type Card struct {
	// ID is the model ID without the scope of a profile.
	ID string

	// OutputWeight is how many tokens of quota one token of output uses on
	// the runtime endpoint.
	OutputWeight int64

	// Retires is the earliest date AWS announced for the end.
	Retires string

	// ContextWindow and MaxOutput are the sizes on the card. AWS rounds
	// some of them, such as `1M`. 0 means that the card has none.
	ContextWindow int64

	// MaxOutput is the most tokens of output.
	MaxOutput int64

	// RegionOnly is set when the card lists no cross-region profile.
	RegionOnly bool
}

// cards are from https://docs.aws.amazon.com/bedrock/latest/userguide/model-cards.html.
// A card without a rate gets 1: "unless otherwise specified in the model
// card", https://docs.aws.amazon.com/bedrock/latest/userguide/quotas-token-burndown.html.
// That is the case for GPT-5.5, Ergo and MiniMax.
var cards = map[string]Card{
	"claude-fable-5-2":         {ID: "anthropic.claude-fable-5-2", OutputWeight: 10, Retires: "2027-11-09", ContextWindow: 1_000_000, MaxOutput: 128_000},
	"claude-haiku-5-5":         {ID: "anthropic.claude-haiku-5-5", OutputWeight: 10, Retires: "2027-10-07", ContextWindow: 1_000_000, MaxOutput: 128_000},
	"claude-opus-4-8":          {ID: "anthropic.claude-opus-4-8", OutputWeight: 15, Retires: "2027-05-28", ContextWindow: 1_000_000, MaxOutput: 128_000},
	"claude-opus-5":            {ID: "anthropic.claude-opus-5", OutputWeight: 10, Retires: "2027-07-24", ContextWindow: 1_000_000, MaxOutput: 128_000},
	"claude-opus-5-5":          {ID: "anthropic.claude-opus-5-5", OutputWeight: 10, Retires: "2027-09-22", ContextWindow: 1_000_000, MaxOutput: 128_000},
	"claude-sonnet-5":          {ID: "anthropic.claude-sonnet-5", OutputWeight: 10, Retires: "2027-06-30", ContextWindow: 1_000_000, MaxOutput: 128_000},
	"claude-sonnet-5-5":        {ID: "anthropic.claude-sonnet-5-5", OutputWeight: 10, Retires: "2027-09-28", ContextWindow: 1_000_000, MaxOutput: 128_000},
	"ergo-1-0":                 {ID: "amazon.ergo-1.0", OutputWeight: 1, ContextWindow: 1_000_000, MaxOutput: 131_072},
	"glm-5-3":                  {ID: "zai.glm-5.3", OutputWeight: 10, ContextWindow: 1_000_000, MaxOutput: 128_000},
	"gpt-5-5":                  {ID: "openai.gpt-5.5", OutputWeight: 1, Retires: "2027-06-01", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-5-6-luna":             {ID: "openai.gpt-5.6-luna", OutputWeight: 10, Retires: "2027-07-13", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-5-6-sol":              {ID: "openai.gpt-5.6-sol", OutputWeight: 10, Retires: "2027-07-13", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-5-6-terra":            {ID: "openai.gpt-5.6-terra", OutputWeight: 10, Retires: "2027-07-13", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-6-astra":              {ID: "openai.gpt-6-astra", OutputWeight: 10, Retires: "2027-09-08", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-6-luna":               {ID: "openai.gpt-6-luna", OutputWeight: 10, Retires: "2027-09-22", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-6-sol":                {ID: "openai.gpt-6-sol", OutputWeight: 10, Retires: "2027-09-22", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-6-1-sol":              {ID: "openai.gpt-6.1-sol", OutputWeight: 10, ContextWindow: 1_000_000, MaxOutput: 131_072},
	"gpt-6-1-terra":            {ID: "openai.gpt-6.1-terra", OutputWeight: 10, Retires: "2027-10-26", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-6-2-astra":            {ID: "openai.gpt-6.2-astra", OutputWeight: 10, Retires: "2027-11-17", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-6-2-sol":              {ID: "openai.gpt-6.2-sol", OutputWeight: 10, ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-6-3-astra":            {ID: "openai.gpt-6.3-astra", OutputWeight: 10, Retires: "2027-12-11", ContextWindow: 1_050_000, MaxOutput: 130_000},
	"gpt-daybreak-blue-6-luna": {ID: "openai.gpt-daybreak-blue-6-luna", OutputWeight: 10, Retires: "2027-12-01", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"gpt-daybreak-blue-6-sol":  {ID: "openai.gpt-daybreak-blue-6-sol", OutputWeight: 10, Retires: "2027-12-01", ContextWindow: 1_050_000, MaxOutput: 128_000},
	"kimi-k3":                  {ID: "moonshotai.kimi-k3", OutputWeight: 10, ContextWindow: 1_000_000},
	"minimax-m2-5":             {ID: "minimax.minimax-m2.5", OutputWeight: 1, Retires: "2027-02-12", ContextWindow: 196_000, MaxOutput: 8_000, RegionOnly: true},
}

// BedrockCard returns the facts about a model. The name can be in any
// provider's spelling.
func BedrockCard(model string) (Card, bool) {
	card, exists := cards[Key(model)]

	return card, exists
}

// LongContext returns the input size above which every provider charges the
// higher rates of a model, or 0 if none is documented. Price lists only say
// "long context".
//
// GPT: the tiers in https://ai-gateway.vercel.sh/v1/models and the cards of
// OpenAI's models on Bedrock. Haiku 5.5: its card. Grok 4.7: Vercel's tiers.
func LongContext(model string) int64 {
	switch key := Key(model); {
	case IsGPT(model):
		return longGPT
	case key == "claude-haiku-5-5":
		return longHaiku
	case key == "grok-4-7":
		return longGrok
	default:
		return 0
	}
}
