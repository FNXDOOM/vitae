import "server-only";

import { AiProvider } from "@/generated/prisma/enums";
import { recordUsage } from "@/lib/usage-data";

import { loadAiConfig, type AiConfig } from "./config";
import { AiError } from "./errors";
import { providerOption } from "./provider-options";
import type { AIProvider } from "./provider";
import { AnthropicProvider } from "./providers/anthropic";
import { LocalProvider } from "./providers/local";
import { LmStudioProvider } from "./providers/lmstudio";
import { MistralProvider } from "./providers/mistral";
import { OpenAICompatibleProvider } from "./providers/openai-compatible";
import { namedWhenUnreachable } from "./unreachable";

export { AiError } from "./errors";
export type { AIProvider,    } from "./provider";

/**
 * A provider for `config`, keeping each answer's tokens for the Usage screen.
 * A saved key that can't be read stops hosted providers with a clear message,
 * and one that can't be reached says which provider and address it is (E37-2).
 */
type Execution = "standard" | "mobile-regeneration";

export function createProvider(config: AiConfig, execution: Execution = "standard"): AIProvider {
  // A lost response can hide a completed generation. The mobile job must
  // quarantine that attempt before another request can be considered.
  const maxRetries = execution === "mobile-regeneration" ? 0 : 1;
  return namedWhenUnreachable(providerFor(config, maxRetries), config.provider, config.baseUrl);
}

function providerFor(config: AiConfig, maxRetries: 0 | 1): AIProvider {
  const { provider, baseUrl, model, apiKey, apiKeyProblem, timeoutMs, thinking } = config;
  if (apiKeyProblem && providerOption(provider).apiKey) throw AiError.config(apiKeyProblem);
  switch (provider) {
    case AiProvider.LOCAL:
      return new LocalProvider(baseUrl, model, timeoutMs, recordUsage, thinking, maxRetries);
    case AiProvider.OPENAI:
      return new OpenAICompatibleProvider("OPENAI", baseUrl, apiKey, model, timeoutMs, recordUsage, thinking, maxRetries);
    case AiProvider.ANTHROPIC:
      return new AnthropicProvider(baseUrl, apiKey, model, timeoutMs, recordUsage, maxRetries);
    case AiProvider.MISTRAL:
      return new MistralProvider(baseUrl, apiKey, model, timeoutMs, recordUsage, maxRetries);
    case AiProvider.LMSTUDIO:
      return new LmStudioProvider(baseUrl, apiKey, model, timeoutMs, recordUsage, maxRetries);
  }
}

/** The provider configured in Settings, or by the DOSSIER_AI_* variables. */
export async function getAiProvider(execution: Execution = "standard"): Promise<AIProvider> {
  return createProvider(await loadAiConfig(), execution);
}
