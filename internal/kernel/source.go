package kernel

import "github.com/google/uuid"

// Source is a snapshot of a retrieved excerpt. It stays readable if the
// original document is removed after the message was sent.
type Source struct {
	ChunkID    int64     `json:"chunk_id"`
	DocumentID uuid.UUID `json:"document_id"`
	Title      string    `json:"title"`
	Section    string    `json:"section,omitempty"`
	Content    string    `json:"content"`
	ChunkIndex int32     `json:"chunk_index"`
	Similarity float64   `json:"similarity"`
	Score      float64   `json:"rrf_score"`
}
