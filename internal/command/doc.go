// Package command defines the synchronous named commands of the editor. It
// holds the Registry of commands (Info plus Execute), the immutable Context
// snapshot a command reads, the typed intents and results it returns, and the
// plain-data Binding and Operation types. It imports only the standard library;
// the root model carries out every intent.
package command
