package ai

import (
	"encoding/json"
	"regexp"
	"strings"

	semantic "CommitIssues/internal/semantic"
	"CommitIssues/internal/toon"
)

func encodeCollisionPayload(collision semantic.DiffItem, format string) (string, error) {
	var body string
	if format == "json" {
		data, err := json.Marshal(collision)
		if err != nil {
			return "", err
		}
		body = string(data)
	} else {
		encoded, err := toon.Marshal(collision)
		if err != nil {
			return "", err
		}
		body = encoded
	}

	var sb strings.Builder
	sb.WriteString("<conflict_data>\n<file_name>" + sanitizeBoundary(collision.File) + "</file_name>\n")
	for _, part := range [...]struct{ tag, code string }{
		{"base_code", collision.BaseContent}, {"ours_code", collision.OurContent}, {"theirs_code", collision.TheirContent},
	} {
		sb.WriteString("<" + part.tag + ">\n" + sanitizeBoundary(part.code) + "\n</" + part.tag + ">\n")
	}
	sb.WriteString("<structured_payload format=\"" + format + "\">\n" + sanitizeBoundary(body) + "\n</structured_payload>\n</conflict_data>")
	return sb.String(), nil
}

var boundaryTagRe = regexp.MustCompile(`(?i)<(/?\s*(?:conflict_data|file_name|base_code|ours_code|theirs_code|structured_payload|context)\b(?:[^>]*>)?)`)

// sanitizeBoundary escapes prompt delimiters found in source code so a file cannot close its own data block.
func sanitizeBoundary(s string) string {
	return boundaryTagRe.ReplaceAllStringFunc(s, func(match string) string {
		return "&lt;" + strings.ReplaceAll(strings.TrimPrefix(match, "<"), ">", "&gt;")
	})
}

func wrapContextPrompt(text string) string {
	return "<context>\n" + sanitizeBoundary(text) + "\n</context>"
}
