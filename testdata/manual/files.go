// Package manual stores the public demo fixtures offered by the Telegram bot.
package manual

import _ "embed"

var (
	//go:embed delivery.txt
	Delivery string

	//go:embed returns.md
	Returns string

	//go:embed guide.html
	Guide string
)
