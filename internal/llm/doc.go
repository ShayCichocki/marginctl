// Package llm is the transport for LLM requests: a hand-rolled HTTP client for
// the providers in the config provider table (anthropic, openai, vercel,
// chatgpt), with no vendor SDK. It builds requests, sends them, reads responses
// and streams, and classifies failures. It holds no prompts and no budgeting
// (package llmcmd owns those), and it imports neither command nor state.
//
// # Providers and wire families
//
// config.ProviderSpec names each provider's default endpoint, default model,
// credential kind, and wire family. The wire family chooses the request body
// and the stream decoder: Anthropic Messages (/v1/messages), Chat Completions
// (openai and vercel, /v1/chat/completions), and the Responses API (chatgpt).
// An unknown provider name is a configuration error (config.UnknownProviderError)
// and nothing is sent. The endpoint is the full POST URL and is used verbatim,
// except that chatgpt accepts only https://chatgpt.com or a loopback host
// (CheckChatGPTEndpoint); the send path and the 401 retry check it again.
//
// modelRequiresMaxCompletionTokens is a prefix heuristic (o-series and gpt-N
// with N >= 5) that sends max_completion_tokens; other Chat Completions models
// get max_tokens. Chat Completions returns 400 for max_tokens on GPT-5+ and
// o-series, so a new model family the heuristic misses needs a one-line update.
//
// # One-shot calls and retries
//
// Complete returns (text, Usage, error). For anthropic, openai, and vercel it
// runs under one deadline, the client's timeout. Client.send retries 429, 500,
// 502, 503, 529, and connection errors up to maxRetries times with exponential
// backoff, honoring Retry-After (seconds or HTTP date), all within that
// deadline. A cancel or timeout during backoff is reported as such (ctxError),
// never as the last HTTP status. A timeout matches context.DeadlineExceeded.
//
// # Streaming
//
// CompleteStream returns a channel of StreamEvent. Every provider shares one
// SSE read loop, readSSE, parameterized by an sseDecoder chosen from the wire
// family (anthropicDecoder, chatCompletionsDecoder, responsesDecoder). A decoder
// turns one event into a delta, a last flag, and a verdict (usage, refusal,
// stop error). Anthropic and Responses streams are read to EOF; the Chat
// Completions stream stops at [DONE].
//
// The client's timeout is an idle timeout for streams (idleWatchdog): it bounds
// the wait for the response to start and each gap in the body, resets on every
// byte read, and pauses while the producer waits on the consumer. A per-client
// cap (10 minutes by default) bounds the whole stream. Both failures are
// streamTimeoutErrors that match context.DeadlineExceeded and their own kind,
// so a consumer can tell them from a user cancel. Streaming requests make a
// single attempt and do not retry rate-limit, server, or connection failures.
// The producer gives up every delta send when its context ends, so a cancelled
// or superseded stream cannot leak; sendTerminal always delivers the single
// terminal event to a consumer that keeps reading, and after the caller cancels
// it waits at most the per-client terminal grace.
//
// # Finish reasons
//
// finishCompletion (finish.go) is the one verdict for every provider path,
// one-shot and stream: a refusal, then any abnormal stop reason from the
// per-provider tables (ErrTruncated, ErrRefused, or an error naming the reason,
// including unknown reasons), then empty text, so a response cut off before any
// text reports truncation. A missing reason counts as normal when the path's
// terminal marker arrived. Chat Completions also accepts eos, eos_token,
// end_turn, and stop_sequence as normal completion.
//
// # ChatGPT
//
// The chatgpt provider uses the private Codex-style contract at
// https://chatgpt.com/backend-api/codex/responses. It is not a stable public
// OpenAI API. The backend speaks the Responses API: it rejects messages,
// max_tokens, and max_output_tokens (it accepts only the parameters the Codex
// CLI sends, so there is no token cap), and it defaults store to true. A
// violation returns 400 {"detail":"..."}. newResponsesRequest therefore builds
// system instructions, a structured input array, store false, and stream true.
//
// The backend requires streaming, so completeChatGPT consumes the Responses SSE
// through readSSE and runs under the stream timing rules (runTimed): the idle
// timeout and the duration cap apply to one-shot calls too. It retries opening
// the stream (openResponsesStreamRetrying) but never restarts a partially
// consumed one. responsesDecoder handles response.output_text.delta, refusals,
// response.completed, response.incomplete (no reason or max_output_tokens is
// truncated, content_filter is a refusal, any other reason is an error naming
// it, on response.completed too), and response.failed, including usage.
// withChatGPTRefresh applies the endpoint check and a single refresh-and-retry
// after a 401.
//
// # Credentials
//
// A credentialSource supplies request credentials: a fixed API key, or the
// ChatGPT sign-in read from the auth store. ChatGPT refresh is single-flight per
// credential source. It re-reads the store inside the flight, runs on its own
// 30-second context (never the request's), and lets each waiter give up on its
// own context. A completed refresh is persisted even if the request that
// triggered it was cancelled. When the re-read shows a different refresh token
// than the one the refresh presented (a newer sign-in or refresh replaced it),
// the refresh leaves the store alone and uses what the store holds. On
// invalid_grant it deletes the store only if a re-read still shows the refresh
// token it presented. A token response without expires_in stores no expiry
// (TokenSet.ExpiresAt returns the zero time); such a token is refreshed only
// after a 401.
package llm
