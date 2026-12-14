package kernel

import "github.com/google/uuid"

// Source is a versioned excerpt. Read paths redact inaccessible revisions.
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
