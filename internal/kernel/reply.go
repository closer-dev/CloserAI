package kernel

// ReplyPart addresses one question, possibly assembled from several messages.
// Numbers refer to the one-based positions of messages in the current turn.
type ReplyPart struct {
	Detail   string
	Messages []int
	Text     string
	Sources  []Source
	Handoff  bool
	Reason   string
}
