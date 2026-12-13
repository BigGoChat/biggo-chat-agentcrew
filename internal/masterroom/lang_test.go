package masterroom

import "github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"

// The tests read the messages as they are written in the code, whatever
// the locale of the machine they run on.
func init() { i18n.Use(i18n.Source) }
