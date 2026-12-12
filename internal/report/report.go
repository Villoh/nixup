// Package report renders check results and upstream reviews as terminal text or Markdown.
package report

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Villoh/nixup/internal/check"
	"github.com/Villoh/nixup/internal/gh"
	"github.com/Villoh/nixup/internal/inventory"
	"github.com/Villoh/nixup/internal/ui"
	"github.com/Villoh/nixup/internal/ver"
)

// maxNotes caps how many release notes are shown per update; the compare link has the rest.
const maxNotes = 3

// statusColor is the SGR color of each STATUS value.
var statusColor = map[string]int{"ok": 32, "major": 31, "minor": 33, "info": 36, "error": 31}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	return strings.Join(lines, "\n")
}

// status is the STATUS column: ok, info, error, or for an update the size of its jump
// (major, minor, patch), or "update" when the version has none (a commit, a date).
func status(r check.Row) string {
	if r.Status != check.Outdated {
		return r.Status
	}
	switch r.Bump {
	case ver.Major, ver.Minor, ver.Patch:
		return string(r.Bump)
	}
	return "update"
}

// Text prints check results as one table. Up-to-date rows are always counted, and only
// shown when all is set; with review, the upstream changes of each update follow the table.
func Text(t *ui.Term, rows []check.Row, all, review bool) {
	var shown []check.Row
	updates, info, errs, ok := 0, 0, 0, 0
	for _, r := range rows {
		switch {
		case r.Status == check.OK:
			ok++
			if !all {
				continue
			}
		case r.Status == check.Outdated:
			updates++
		case r.Status == check.Info:
			info++
		case r.Status == check.Error:
			errs++
		}
		shown = append(shown, r)
	}
	if len(shown) > 0 {
		header := []string{"SOURCE", "NAME", "CURRENT", "LATEST", "STATUS", "NOTE"}
		cells := make([][]string, len(shown))
		anyNote := false
		for i, r := range shown {
			note := r.Note
			if note == "nixup update "+r.Name { // what every update says: no news
				note = ""
			}
			if r.Hint != "" {
				note = strings.TrimPrefix(note+" · "+r.Hint, " · ")
			}
			anyNote = anyNote || note != ""
			cells[i] = []string{check.Source(r.Section), r.Name, r.Current, r.Latest, status(r), note}
		}
		if !anyNote { // no column of blanks
			header = header[:5]
			for i := range cells {
				cells[i] = cells[i][:5]
			}
		}
		Table(t, header, cells,
			func(row, col int) int {
				if col == 4 {
					return statusColor[cells[row][4]]
				}
				return 0
			})
		t.Println()
	}
	var sum []string
	if updates > 0 {
		u := fmt.Sprintf("%d to update", updates)
		sum = append(sum, u)
	}
	if info > 0 {
		sum = append(sum, fmt.Sprintf("%d info", info))
	}
	if errs > 0 {
		sum = append(sum, plural(errs, "error", "errors"))
	}
	switch {
	case ok > 0 && all:
		sum = append(sum, fmt.Sprintf("%d up to date", ok))
	case ok > 0:
		sum = append(sum, fmt.Sprintf("%d up to date (--all to show them)", ok))
	}
	if updates == 0 && errs == 0 {
		sum = append([]string{"Everything is up to date."}, sum...)
	}
	t.Println(t.Paint(strings.Join(sum, " · "), 2))
	if !review {
		return
	}
	for _, r := range shown {
		if r.Review != nil {
			t.Printf("\n%s %s  %s → %s\n", t.Bold(r.Name), t.Paint(check.Source(r.Section), 2), r.Current, r.Latest)
			t.Printf("%s", ReviewText(r.Review, "  "))
		}
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// minLastWidth is the least room the last column needs to be worth wrapping; on a terminal
// narrower than that it is left to the terminal.
const minLastWidth = 20

// wrap breaks s into lines of at most w runes at spaces (a longer word is split). w <= 0
// leaves s whole.
func wrap(s string, w int) []string {
	if w <= 0 || utf8.RuneCountInString(s) <= w {
		return []string{s}
	}
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		for utf8.RuneCountInString(word) > w {
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			r := []rune(word)
			lines = append(lines, string(r[:w]))
			word = string(r[w:])
		}
		switch {
		case cur == "":
			cur = word
		case utf8.RuneCountInString(cur)+1+utf8.RuneCountInString(word) <= w:
			cur += " " + word
		default:
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// Table prints rows under a dim header row. Every column but the last is as wide as its widest
// cell; the last one is wrapped to what is left of the terminal's width, under its own
// column, and is never cut. Without a known width, or with too little room, nothing wraps. color returns an SGR code
// for a cell, 0 for none.
func Table(t *ui.Term, header []string, rows [][]string, color func(row, col int) int) {
	last := len(header) - 1
	width := make([]int, len(header))
	for _, r := range append([][]string{header}, rows...) {
		for c := 0; c < last && c < len(r); c++ {
			width[c] = max(width[c], utf8.RuneCountInString(r[c]))
		}
	}
	indent := 0
	for c := 0; c < last; c++ {
		indent += width[c] + 2
	}
	room := 0
	if t.Width-indent >= minLastWidth {
		room = t.Width - indent
	}
	line := func(r []string, paint func(c int, s string) string) {
		var b strings.Builder
		for c := 0; c < last; c++ {
			s := ""
			if c < len(r) {
				s = r[c]
			}
			b.WriteString(paint(c, s) + strings.Repeat(" ", width[c]-utf8.RuneCountInString(s)+2))
		}
		tail := ""
		if last < len(r) {
			tail = r[last]
		}
		parts := wrap(tail, room)
		b.WriteString(paint(last, parts[0]))
		t.Println(strings.TrimRight(b.String(), " "))
		for _, p := range parts[1:] {
			t.Println(strings.Repeat(" ", indent) + paint(last, p))
		}
	}
	line(header, func(_ int, s string) string { return t.Paint(s, 2) })
	for i, r := range rows {
		line(r, func(c int, s string) string {
			if color != nil && s != "" {
				if code := color(i, c); code != 0 {
					return t.Paint(s, code)
				}
			}
			return s
		})
	}
}

// Markdown lists what is outdated or failing, for a PR body or a CI summary.
func Markdown(rows []check.Row) string {
	var b strings.Builder
	n := 0
	for _, r := range rows {
		if r.Status != check.Outdated && r.Status != check.Error {
			continue
		}
		n++
		version := r.Current
		if r.Latest != "" {
			version += " → " + r.Latest
		}
		fmt.Fprintf(&b, "### %s / %s `%s`\n\n", r.Section, r.Name, version)
		if r.Status == check.Error {
			fmt.Fprintf(&b, "Error: %s\n\n", r.Note)
		}
		if r.Hint != "" {
			fmt.Fprintf(&b, "> → %s\n\n", r.Hint)
		}
		if r.Review != nil {
			b.WriteString(ReviewMarkdown(r.Review) + "\n")
		}
	}
	if n == 0 {
		return "Everything is up to date.\n"
	}
	return b.String()
}

// size is how big the change upstream is: " · 38 files (+1,204 −311)". GitHub lists 300
// files at most, so past that the line counts would be partial and are left out.
func size(r *gh.Review) string {
	switch {
	case r.Files == 0:
		return ""
	case r.Files >= gh.MaxFiles:
		return fmt.Sprintf(" · %d+ files", gh.MaxFiles)
	}
	return fmt.Sprintf(" · %s (+%s −%s)", plural(r.Files, "file", "files"), thousands(r.Additions), thousands(r.Deletions))
}

// thousands writes n with comma separators: 1204 -> "1,204".
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ReviewText renders a review indented under its row.
func ReviewText(r *gh.Review, indent string) string {
	var b strings.Builder
	line := func(f string, a ...any) { fmt.Fprintf(&b, indent+f+"\n", a...) }
	if r.Err != "" {
		line("review unavailable: %s", r.Err)
		return b.String()
	}
	line("source   https://github.com/%s", r.Repo)
	line("changes  %d commits%s  %s", r.Commits, size(r), r.CompareURL)
	for _, s := range r.Subjects {
		line("  · %s", s)
	}
	for i, n := range r.Releases {
		if i == maxNotes {
			line("(+%d more releases: see the compare link)", len(r.Releases)-maxNotes)
			break
		}
		line("notes    %s", n.Tag)
		for _, l := range strings.Split(firstLines(n.Body, 6), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				line("         %s", l)
			}
		}
	}
	if r.SkippedPre > 0 {
		line("(%d prereleases in between not shown)", r.SkippedPre)
	}
	return b.String()
}

var (
	mention = regexp.MustCompile(`(^|\W)@(\w)`)   // @user, @org/team: GitHub notifies them
	issueNo = regexp.MustCompile(`(^|[^&])#(\d)`) // #123, owner/repo#123: GitHub links and backlinks them
)

// quiet keeps pasted upstream text from reaching people and threads that have nothing
// to do with this report. Release notes and commit subjects name real users, issues and
// PRs, and in an issue or PR body of yours each of those would be pinged or would get a
// "mentioned this" entry in its timeline. A zero-width space breaks @user and #123, and
// redirect.github.com, the host Dependabot uses for this, keeps the links but not the backlinks.
func quiet(s string) string {
	s = mention.ReplaceAllString(s, "$1@\u200b$2")
	s = issueNo.ReplaceAllString(s, "$1#\u200b$2")
	return strings.ReplaceAll(s, "https://github.com/", "https://redirect.github.com/")
}

// ReviewMarkdown renders a review for a PR body.
func ReviewMarkdown(r *gh.Review) string {
	if r.Err != "" {
		return fmt.Sprintf("_review unavailable: %s_\n", r.Err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[%s](https://github.com/%s) · [%d commits](%s)%s\n\n", r.Repo, r.Repo, r.Commits, r.CompareURL, size(r))
	for _, s := range r.Subjects {
		fmt.Fprintf(&b, "- %s\n", quiet(s))
	}
	for i, n := range r.Releases {
		if i == maxNotes {
			break
		}
		fmt.Fprintf(&b, "\n<details><summary>%s</summary>\n\n%s\n\n</details>\n", n.Tag, quiet(firstLines(n.Body, 25)))
	}
	return b.String()
}

// List prints the inventory as one table, the errors of failed sources, and a count.
func List(t *ui.Term, groups []inventory.Group) {
	var cells [][]string
	var sum []string
	for _, g := range groups {
		for _, it := range g.Items {
			cells = append(cells, []string{g.Source, it.Name, it.Version, it.Note})
		}
		if n := len(g.Items); n > 0 {
			sum = append(sum, plural(n, g.Source, g.Source+"s"))
		}
	}
	if len(cells) > 0 {
		Table(t, []string{"SOURCE", "NAME", "VERSION", "ORIGIN"}, cells, nil)
		t.Println()
	}
	printErrors(t, groups)
	t.Println(t.Paint(strings.Join(sum, " · "), 2))
}

// Search prints search results as one table, marking with a green ● what is installed.
func Search(t *ui.Term, groups []inventory.Group) {
	var cells [][]string
	more, rev := 0, ""
	for _, g := range groups {
		for _, it := range g.Items {
			mark := ""
			if it.InSystem {
				mark = "●"
			}
			cells = append(cells, []string{g.Source, it.Name, it.Version, mark, it.Note})
		}
		more += g.More
		if g.Rev != "" {
			rev = g.Rev
		}
	}
	if len(cells) > 0 {
		Table(t, []string{"SOURCE", "NAME", "VERSION", "INSTALLED", "DESCRIPTION"}, cells,
			func(_, col int) int {
				if col == 3 {
					return 32
				}
				return 0
			})
		t.Println()
	}
	printErrors(t, groups)
	sum := plural(len(cells), "result", "results")
	if rev != "" {
		sum += " (nixpkgs " + rev + ")"
	}
	if more > 0 {
		sum += fmt.Sprintf(" · %d more not shown (refine the search or raise --limit)", more)
	}
	t.Println(t.Paint(sum, 2))
}

func printErrors(t *ui.Term, groups []inventory.Group) {
	for _, g := range groups {
		if g.Err != "" {
			t.Println(t.Paint(g.Source+": "+g.Err, 31))
		}
	}
}
