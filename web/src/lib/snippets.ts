import { pathPrefix } from "@/lib/address";
import type { Model } from "@/lib/api/types.gen";

/** The gateway's address when the server didn't say: the one this page came from. */
export function gatewayOf(discovered?: string): string {
  if (discovered) return discovered.replace(/\/+$/, "");
  return typeof window === "undefined" ? "https://ai.example.com" : window.location.origin + pathPrefix;
}

export const setupCommands = (gateway: string) => `aigw login ${gateway}\naigw setup`;

/** The format a model speaks without translation. */
export function nativeFormat(model: Pick<Model, "formats">): string {
  return model.formats?.[0] ?? "messages";
}

export function curl(gateway: string, model: Pick<Model, "name" | "formats">): string {
  const name = JSON.stringify(model.name);
  switch (nativeFormat(model)) {
    case "responses":
      return `curl ${gateway}/v1/responses \\
  -H "Authorization: Bearer $(aigw token)" \\
  -H "Content-Type: application/json" \\
  -d '{"model": ${name}, "input": "Say hello in three words."}'`;
    case "chat":
      return `curl ${gateway}/v1/chat/completions \\
  -H "Authorization: Bearer $(aigw token)" \\
  -H "Content-Type: application/json" \\
  -d '{"model": ${name}, "messages": [{"role": "user", "content": "Say hello in three words."}]}'`;
    default:
      return `curl ${gateway}/v1/messages \\
  -H "Authorization: Bearer $(aigw token)" \\
  -H "Content-Type: application/json" \\
  -H "anthropic-version: 2023-06-01" \\
  -d '{"model": ${name}, "max_tokens": 1024, "messages": [{"role": "user", "content": "Say hello in three words."}]}'`;
  }
}

export function python(gateway: string, model: Pick<Model, "name" | "formats">): string {
  const token = `subprocess.run(["aigw", "token"], capture_output=True, text=True, check=True).stdout.strip()`;
  if (nativeFormat(model) === "messages") {
    return `import subprocess

import anthropic

# The token lasts about an hour. Ask for a new one when a request answers 401.
token = ${token}
client = anthropic.Anthropic(base_url="${gateway}", auth_token=token)

message = client.messages.create(
    model="${model.name}",
    max_tokens=1024,
    messages=[{"role": "user", "content": "Say hello in three words."}],
)
print(message.content[0].text)`;
  }
  return `import subprocess

from openai import OpenAI

# The token lasts about an hour. Ask for a new one when a request answers 401.
token = ${token}
client = OpenAI(base_url="${gateway}/v1", api_key=token)

response = client.responses.create(model="${model.name}", input="Say hello in three words.")
print(response.output_text)`;
}

export const claudeCode = (model: Pick<Model, "name">) => `claude --model ${model.name}`;
export const codex = (model: Pick<Model, "name">) => `codex --model ${model.name}`;

/** What \`aigw setup\` writes for Claude Code, so that people can check it or do it by hand. */
export function claudeSettings(gateway: string): string {
  return JSON.stringify(
    {
      apiKeyHelper: "aigw token",
      env: {
        ANTHROPIC_BASE_URL: gateway,
        CLAUDE_CODE_API_KEY_HELPER_TTL_MS: "50000",
        CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: "1",
      },
    },
    null,
    2,
  );
}

export function codexConfig(gateway: string): string {
  return `model_provider = "aigw"

[model_providers.aigw]
name = "AI gateway"
base_url = "${gateway}/v1"
wire_api = "responses"
supports_standalone_web_search = true

[model_providers.aigw.auth]
command = "aigw"
args = ["token"]
refresh_interval_ms = 50000`;
}
