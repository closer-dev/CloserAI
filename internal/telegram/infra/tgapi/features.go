package tgapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"closerai/internal/telegram/domain"
)

type article struct {
	Type        string         `json:"type"`
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	Content     map[string]any `json:"input_message_content"`
}

func inlineArticle(item domain.InlineArticle) article {
	return article{
		Type: "article", ID: item.ID, Title: item.Title, Description: item.Description,
		Content: map[string]any{
			"message_text": item.Text, "link_preview_options": map[string]bool{"is_disabled": true},
		},
	}
}

func (c *Client) AnswerInline(ctx context.Context, token, queryID string, items []domain.InlineArticle) error {
	articles := make([]article, 0, len(items))
	for _, item := range items {
		articles = append(articles, inlineArticle(item))
	}
	return c.call(ctx, token, "answerInlineQuery", map[string]any{
		"inline_query_id": queryID, "results": articles, "is_personal": true, "cache_time": 0,
	}, nil, requestTimeout)
}

func (c *Client) AnswerGuest(ctx context.Context, token, queryID string, item domain.InlineArticle) error {
	return c.call(ctx, token, "answerGuestQuery", map[string]any{
		"guest_query_id": queryID, "result": inlineArticle(item),
	}, nil, requestTimeout)
}

func (c *Client) DownloadFile(ctx context.Context, token, id string, maxBytes int64) ([]byte, error) {
	if id == "" || maxBytes <= 0 {
		return nil, domain.ErrFileUnavailable
	}
	var file struct {
		Path string `json:"file_path"`
		Size int64  `json:"file_size"`
	}
	err := c.call(ctx, token, "getFile", map[string]string{"file_id": id}, &file, requestTimeout)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Code == http.StatusBadRequest {
			return nil, domain.ErrFileUnavailable
		}
		return nil, classify(err)
	}
	if file.Size > maxBytes {
		return nil, domain.ErrFileTooLarge
	}
	segments := strings.Split(file.Path, "/")
	for i, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsRune(segment, '\\') {
			return nil, domain.ErrFileUnavailable
		}
		segments[i] = url.PathEscape(segment)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.serverURL+"/file/bot"+token+"/"+strings.Join(segments, "/"), nil)
	if err != nil {
		return nil, domain.ErrFileUnavailable
	}
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: download: %v", domain.ErrTelegramUnavailable, clean(err, token))
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusForbidden, http.StatusBadRequest:
		return nil, domain.ErrFileUnavailable
	default:
		return nil, fmt.Errorf("%w: download returned HTTP %d", domain.ErrTelegramUnavailable, res.StatusCode)
	}
	if res.ContentLength > maxBytes {
		return nil, domain.ErrFileTooLarge
	}
	content, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: reading file: %v", domain.ErrTelegramUnavailable, clean(err, token))
	}
	if int64(len(content)) > maxBytes {
		return nil, domain.ErrFileTooLarge
	}
	if len(content) == 0 {
		return nil, domain.ErrFileUnavailable
	}
	return content, nil
}
