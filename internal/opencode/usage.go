package opencode

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// UsageRow is one day × provider × model row from the console usage export.
type UsageRow struct {
	Day          string // YYYY-MM-DD
	Provider     string
	Model        string
	Requests     int
	InputTokens  int
	OutputTokens int
	CacheRead    int
	CostUSD      float64
}

// UsageExport downloads the console usage CSV for the last 7, 30 or 90 days,
// newest day first. Any other span is rejected before any HTTP call.
func (c *Client) UsageExport(ctx context.Context, days int) ([]UsageRow, error) {
	switch days {
	case 7, 30, 90:
	default:
		return nil, &Error{
			Code:    codeUpstreamError,
			Message: fmt.Sprintf("usage export supports 7, 30 or 90 days, got %d", days),
		}
	}
	if c.apiKey == "" {
		return nil, &Error{Code: codeUnauthorized, Message: "OpenCode API key is not configured"}
	}

	url := fmt.Sprintf("%s/console/api/v2/usage/export?range=%dd", c.consoleURL, days)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &Error{Code: codeUpstreamError, Message: "build usage request: " + err.Error()}
	}
	c.authorize(httpReq)
	httpReq.Header.Set("Accept", "text/csv")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, transportError(err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, transportError(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newHTTPError(resp.StatusCode, raw)
	}

	rows, err := parseUsageCSV(raw)
	if err != nil {
		return nil, &Error{
			Status:  resp.StatusCode,
			Code:    codeUpstreamError,
			Message: "decode usage CSV: " + err.Error(),
			Body:    truncateBody(raw),
		}
	}
	return rows, nil
}

// parseUsageCSV is header-driven so a reordered or extended export still
// parses; unknown columns are ignored.
func parseUsageCSV(raw []byte) ([]UsageRow, error) {
	reader := csv.NewReader(bytes.NewReader(raw))
	reader.FieldsPerRecord = -1

	header, err := reader.Read()
	if err != nil {
		return nil, err
	}
	columns := make(map[string]int, len(header))
	for i, name := range header {
		columns[strings.TrimSpace(name)] = i
	}

	value := func(record []string, name string) string {
		i, ok := columns[name]
		if !ok || i >= len(record) {
			return ""
		}
		return strings.TrimSpace(record[i])
	}

	var rows []UsageRow
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, UsageRow{
			Day:          value(record, "day"),
			Provider:     value(record, "provider"),
			Model:        value(record, "model"),
			Requests:     parseInt(value(record, "requests")),
			InputTokens:  parseInt(value(record, "input_tokens")),
			OutputTokens: parseInt(value(record, "output_tokens")),
			CacheRead:    parseInt(value(record, "cache_read_tokens")),
			CostUSD:      parseFloat(value(record, "cost_usd")),
		})
	}
	return rows, nil
}

func parseInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func parseFloat(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}
