// Package config loads config.toml and the environment overrides, holds the
// LLM provider table (providers.go), and saves the [llm] keys back to the file
// in place without disturbing comments or other tables. The precedence is
// environment, then file, then defaults.
package config
