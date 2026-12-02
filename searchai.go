package main

// aichat AI fallback for `/` search (see README "Search"), the same idea as
// the add screen's fallback in quickadd/ai.go: nothing is sent unless
// ctrl+a is pressed. It does two different jobs, chosen by what the plain
// local search already found:
//
//   - date wording query.go's parser doesn't cover ("between march and
//     may", "since last year", "past 3 months"): names/places/topics are
//     masked as X1, X2… first (quickadd.MaskText), so only date/range words
//     leave the machine. See searchAIPrompt/searchAIQuery.
//   - a plain keyword search with zero local hits ("dinner" not matching a
//     "BBQ" event): aichat is asked to match titles semantically instead.
//     This one needs the real titles, so it is NOT masked - see
//     semanticPrompt/uniqueTitles. Only titles leave the machine, nothing
//     else from the event (no location, people, description), deduped and
//     capped at semanticTitleCap.
//
//	QUICKCAL_AI=off          disable both (shared with the add screen's flag)
//	QUICKCAL_AI_MODEL=...    aichat model (shared with the add screen's flag)

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/drselump14/qkal/quickadd"
)

// reNeedsSearchAI flags date wording query.go's parser (a single relative
// phrase or named month/year) doesn't handle on its own.
var reNeedsSearchAI = regexp.MustCompile(`(?i)\b(between|since|after|before|past|within|last\s+\d+|next\s+\d+)\b`)

func searchAIEnabled() bool {
	if strings.EqualFold(os.Getenv("QUICKCAL_AI"), "off") {
		return false
	}
	_, err := exec.LookPath("aichat")
	return err == nil
}

// needsSearchAI: only offer it when query.go found no range of its own, so
// a plain "last month" never bothers the network.
func needsSearchAI(raw string, q query) bool {
	return !q.ranged() && reNeedsSearchAI.MatchString(raw)
}

type searchAIResult struct {
	DateFrom *string  `json:"date_from"`
	DateTo   *string  `json:"date_to"`
	Keywords []string `json:"keywords"`
}

type searchAIMsg struct {
	text string
	res  *searchAIResult
	err  error
}

func runSearchAICmd(text string) tea.Cmd {
	return func() tea.Msg {
		r, err := searchAIParse(text, time.Now())
		return searchAIMsg{text, r, err}
	}
}

func searchAIPrompt(text string, now time.Time) string {
	return fmt.Sprintf(`Now: %s (%s), timezone %s. Weeks start Monday.
Extract a calendar search filter from the text below. X1, X2… stand for hidden words (names, places, topics): copy them unchanged into keywords, never translate or drop them.
Rules: a date range ("between march and may", "since 2023", "past 3 months", "last 2 weeks") sets date_from and/or date_to (YYYY-MM-DD); leave the side it doesn't bound null ("since 2023" -> date_from set, date_to null); a single day/month/year sets both to its range; with no date reference leave both null. keywords = every remaining word, lowercase except placeholders, in order, date/range words removed.
Reply with ONLY minified JSON, no prose, no code fence: {"date_from":"YYYY-MM-DD"|null,"date_to":"YYYY-MM-DD"|null,"keywords":[string,...]}
Text: %s`, now.Format("2006-01-02 15:04"), now.Format("Monday"), now.Location(), text)
}

func aichatAsk(ctx context.Context, prompt string) (string, error) {
	args := []string{"-S"}
	if m := os.Getenv("QUICKCAL_AI_MODEL"); m != "" {
		args = append(args, "-m", m)
	}
	args = append(args, prompt)
	out, err := exec.CommandContext(ctx, "aichat", args...).CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return "", fmt.Errorf("aichat: %s", lines[0])
	}
	return string(out), nil
}

// extractSearchAIJSON takes the outermost {...}, tolerating fences or chatter.
func extractSearchAIJSON(out string) (*searchAIResult, error) {
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if i < 0 || j < i {
		return nil, fmt.Errorf("no JSON in reply: %.60q", out)
	}
	var r searchAIResult
	if err := json.Unmarshal([]byte(out[i:j+1]), &r); err != nil {
		return nil, fmt.Errorf("bad JSON: %w", err)
	}
	return &r, nil
}

// searchAIParse sends the masked text and restores names/places in the reply.
func searchAIParse(text string, now time.Time) (*searchAIResult, error) {
	sent, mk := quickadd.MaskText(text)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	out, err := aichatAsk(ctx, searchAIPrompt(sent, now))
	if err != nil {
		return nil, err
	}
	r, err := extractSearchAIJSON(out)
	if err != nil {
		return nil, err
	}
	for i, k := range r.Keywords {
		r.Keywords[i] = mk.Restore(k)
	}
	return r, nil
}

// searchAIQuery turns a result into a query for filterWith. An open range
// ("since 2023") clamps to the search's own bounds (its furthest ctrl+b
// reach / searchAhead) rather than an arbitrary date, so a daily repeating
// event never gets expanded across an unbounded span.
func (s *search) searchAIQuery(r *searchAIResult) query {
	var q query
	q.words = r.Keywords
	if (r.DateFrom == nil || *r.DateFrom == "") && (r.DateTo == nil || *r.DateTo == "") {
		return q
	}
	td := today()
	lo, hi := td.AddDate(-searchBacks[len(searchBacks)-1], 0, 0), td.AddDate(searchAhead, 0, 0)
	if r.DateFrom != nil && *r.DateFrom != "" {
		if d, err := time.ParseInLocation("2006-01-02", *r.DateFrom, td.Location()); err == nil {
			lo = d
		}
	}
	if r.DateTo != nil && *r.DateTo != "" {
		if d, err := time.ParseInLocation("2006-01-02", *r.DateTo, td.Location()); err == nil {
			hi = d
		}
	}
	q.lo, q.hi = lo, hi
	q.label = "✨ " + q.lo.Format("Jan 2 2006") + "–" + q.hi.Format("Jan 2 2006")
	return q
}

// searchAIStatus is appended to the search header: a ctrl+a hint, an
// "asking…" spinner line, or an error, blank once the result is showing
// (the "✨" range/label, or the matched titles, already say so).
func (s *search) searchAIStatus() string {
	switch s.aiState {
	case "", "done":
		return ""
	case "hint":
		return "  ✨ ctrl+a: ask " + quickadd.AITarget()
	case "asking":
		return "  ✨ asking " + quickadd.AITarget() + "…"
	case "no match":
		return "  ✨ " + quickadd.AITarget() + " found nothing either"
	default:
		return "  ✨ " + s.aiState
	}
}

// ---- semantic title match: a plain keyword search with zero local hits ----

const semanticTitleCap = 300

// uniqueTitles is the candidate list sent to aichat: every distinct event
// title in the window, nothing else (no location, people, description).
func uniqueTitles(evs []Event, max int) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range evs {
		t := strings.TrimSpace(e.Title)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) >= max {
			break
		}
	}
	return out
}

type searchSemanticMsg struct {
	text   string
	titles []string
	err    error
}

func runSemanticCmd(query string, candidates []string) tea.Cmd {
	return func() tea.Msg {
		titles, err := semanticMatch(query, candidates)
		return searchSemanticMsg{query, titles, err}
	}
}

func semanticPrompt(query string, candidates []string) string {
	return fmt.Sprintf(`Calendar event titles, one per line:
%s

Which of the titles above could plausibly match this search, even if the words differ (e.g. "dinner" matching "BBQ", a nickname matching a name, a near-typo)? Reply with ONLY a minified JSON array of the exact matching title strings, no prose, no code fence. If none match, reply [].
Search: %s`, strings.Join(candidates, "\n"), query)
}

// extractJSONArray takes the outermost [...], tolerating fences or chatter.
func extractJSONArray(out string) ([]string, error) {
	i, j := strings.Index(out, "["), strings.LastIndex(out, "]")
	if i < 0 || j < i {
		return nil, fmt.Errorf("no JSON array in reply: %.60q", out)
	}
	var arr []string
	if err := json.Unmarshal([]byte(out[i:j+1]), &arr); err != nil {
		return nil, fmt.Errorf("bad JSON: %w", err)
	}
	return arr, nil
}

func semanticMatch(query string, candidates []string) ([]string, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	out, err := aichatAsk(ctx, semanticPrompt(query, candidates))
	if err != nil {
		return nil, err
	}
	return extractJSONArray(out)
}
