// Command gedvalidate is the strict external check of the GEDCOM files this
// application writes: zero errors from an independent validator, with only
// the custom tags _UID and _PRIM allowed.
//
// It is a module of its own on purpose. The validator is a third-party
// library (github.com/cacack/gedcom-go, pinned in go.mod) that must never
// enter the application's module graph, and nothing here imports the
// application's own GEDCOM code: a mistake in internal/gedcom cannot hide
// itself by being made twice.
//
// A file passes when all of these find nothing:
//
//  1. The form of the file, checked here line by line against the GEDCOM
//     5.5.1 rules that the library's reader forgives: UTF-8 without a byte
//     order mark, LF line ends, no line over 255 bytes, levels without gaps,
//     tag and xref syntax, doubled @ signs, HEAD first and TRLR last, every
//     pointer with a record to point to, and no custom tag (one that starts
//     with "_") outside the allow-list. And the rules of the links that the
//     library's validator lets pass: a pointer only where one belongs and
//     to a record of the right kind (HUSB, WIFE and CHIL to a person, FAMS
//     and FAMC to a family, SUBM to a submitter), no link twice in one
//     record (the same child twice in a family, the same family twice on a
//     person), no value on a record line, a NAME with no slash or exactly
//     two, GEDC.VERS exactly 5.5.1, SEX one of M, F and U, _PRIM only below
//     OBJE, and no _UID value on two lines.
//  2. The library's strict decode (it stops at the first syntax error).
//  3. The library's lenient decode, which reports what it had to recover
//     from: every diagnostic of any severity counts as a failure.
//  4. The library's validator with the grammar check switched on, which
//     holds every structure against the 5.5.1 structure tables (what may
//     stand where, how often, required lines, enumerations, value forms),
//     plus its header, cross-reference and custom-tag checks. Findings of
//     every severity count as failures.
//
// The validator also has opinions about the content of a tree (a death
// before a birth, a child older than its parent, people who look alike, a
// person without a name or a birth date). Those say nothing about whether
// the file is valid GEDCOM, and the test trees are filled with random dates
// on purpose, so the codes listed in contentCodes are left out, by name.
//
// Usage: gedvalidate [-allow _UID,_PRIM] [-v] file.ged ...
// Exit status 0 when every file passes, 1 otherwise.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/cacack/gedcom-go/v3/decoder"
	"github.com/cacack/gedcom-go/v3/validator"
)

// contentCodes are the validator's findings about the plausibility or
// completeness of the family data, not about the GEDCOM form. They are the
// only findings that do not fail a file.
var contentCodes = []string{
	validator.CodeDeathBeforeBirth,
	validator.CodeChildBeforeParent,
	validator.CodeMarriageBeforeBirth,
	validator.CodeImpossibleAge,
	validator.CodeUnreasonableParentAge,
	validator.CodeBurialBeforeDeath,
	validator.CodeChristeningBeforeBirth,
	validator.CodeMarriageAfterDeath,
	validator.CodeBirthAfterParentDeath,
	validator.CodePotentialDuplicate,
	validator.CodeDuplicateDetectionLimited,
	validator.CodeMissingBirthDate,
	validator.CodeMissingDeathDate,
	validator.CodeMissingName,
	validator.CodeNoSources,
	// A family with no member at all is legal GEDCOM (every line of FAM is
	// optional); the application never leaves one behind, and its own tests
	// say so.
	validator.CodeEmptyFamily,
}

// Finding is one reason a file fails.
type Finding struct {
	Stage string // form, strict-decode, decode, validate
	Line  int    // 1-based, 0 when unknown
	Code  string
	Text  string
}

func (f Finding) String() string {
	where := ""
	if f.Line > 0 {
		where = fmt.Sprintf(" line %d:", f.Line)
	}
	return fmt.Sprintf("[%s]%s %s: %s", f.Stage, where, f.Code, f.Text)
}

var (
	// level, optional xref, tag, optional value. A level has no leading
	// zero and at most two digits; a tag is at most 31 characters; an xref
	// is at most 22 characters with its @ signs (GEDCOM 5.5.1, chapter 1).
	lineRE = regexp.MustCompile(`^(0|[1-9][0-9]?) (?:@([A-Za-z0-9][A-Za-z0-9_\-:!.]{0,19})@ )?([A-Z_][A-Z0-9_]{0,30})(?: (.*))?$`)
	// A value that is a pointer and nothing else.
	pointerRE = regexp.MustCompile(`^@[A-Za-z0-9][A-Za-z0-9_\-:!.]{0,19}@$`)
)

// What the links of a file must look like (GEDCOM 5.5.1, chapter 2).
var (
	// pointsTo: the tags whose value may be a pointer, and the kind of
	// record it has to reach.
	pointsTo = map[string]string{
		"HUSB": "INDI", "WIFE": "INDI", "CHIL": "INDI", "ALIA": "INDI", "ASSO": "INDI",
		"FAMC": "FAM", "FAMS": "FAM",
		"SUBM": "SUBM", "ANCI": "SUBM", "DESI": "SUBM", "SUBN": "SUBN",
		"NOTE": "NOTE", "SOUR": "SOUR", "OBJE": "OBJE", "REPO": "REPO",
	}
	// mustPoint: the tags below a record line whose value is always a
	// pointer (a NOTE, SOUR or OBJE line may hold its content instead).
	mustPoint = map[string]bool{"HUSB": true, "WIFE": true, "CHIL": true, "FAMC": true, "FAMS": true, "SUBM": true}
	// linkGroup: the links of which a record has each at most once. HUSB
	// and WIFE count as one: nobody is both partners of a family.
	linkGroup = map[string]string{"HUSB": "partner", "WIFE": "partner", "CHIL": "CHIL", "FAMC": "FAMC", "FAMS": "FAMS"}
	// noValue: the records whose first line is the xref and the tag and
	// nothing else (a NOTE record carries its text there).
	noValue = map[string]bool{"INDI": true, "FAM": true, "SUBM": true, "SUBN": true, "SOUR": true, "REPO": true, "OBJE": true}
)

// checkForm is stage 1: the rules of the file form. It shares no code with
// the application or with the library.
func checkForm(data []byte, allow map[string]bool) []Finding {
	var out []Finding
	add := func(line int, code, format string, args ...any) {
		out = append(out, Finding{Stage: "form", Line: line, Code: code, Text: fmt.Sprintf(format, args...)})
	}
	if len(data) == 0 {
		add(0, "EMPTY_FILE", "the file is empty")
		return out
	}
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		add(1, "BYTE_ORDER_MARK", "the file starts with a byte order mark")
		data = data[3:]
	}
	if !utf8.Valid(data) {
		add(0, "NOT_UTF8", "the file is not valid UTF-8")
	}
	if data[len(data)-1] != '\n' {
		add(0, "NO_FINAL_NEWLINE", "the last line has no line end")
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	prev := -1
	defined := map[string]int{}
	kind := map[string]string{} // xref -> tag of its record
	type pointer struct {
		line int
		tag  string
		to   string
	}
	var pointers []pointer
	var (
		path   []string       // the tags from the record line down to the line before this one
		record string         // tag of the record the line is in
		links  map[string]int // links of this record: group and target -> line
		uids   = map[string]int{}
	)
	for i, raw := range lines {
		n := i + 1
		if len(raw)+1 > 255 {
			add(n, "LINE_TOO_LONG", "%d bytes with the line end (at most 255)", len(raw)+1)
		}
		for _, r := range raw {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
				add(n, "CONTROL_CHARACTER", "U+%04X in the line", r)
				break
			}
		}
		m := lineRE.FindStringSubmatch(raw)
		if m == nil {
			add(n, "NOT_A_GEDCOM_LINE", "%q", clip(raw))
			continue
		}
		level := int(m[1][0] - '0')
		if len(m[1]) == 2 {
			level = level*10 + int(m[1][1]-'0')
		}
		xref, tag, value := m[2], m[3], m[4]
		if level > prev+1 {
			add(n, "LEVEL_JUMP", "level %d after level %d", level, prev)
		}
		prev = level
		if value == "" && strings.HasSuffix(raw, " ") {
			add(n, "TRAILING_SPACE", "a space after the tag but no value")
		}
		if value != strings.TrimRight(value, " ") && tag != "CONC" && tag != "CONT" {
			add(n, "TRAILING_SPACE", "the value ends in a space")
		}
		if strings.HasPrefix(value, " ") && tag != "CONC" && tag != "CONT" {
			add(n, "LEADING_SPACE", "the value starts with a space")
		}
		if xref != "" {
			if level != 0 {
				add(n, "XREF_BELOW_RECORD", "an xref on a level %d line", level)
			}
			if first, dup := defined[xref]; dup {
				add(n, "DUPLICATE_XREF", "@%s@ is already defined on line %d", xref, first)
			} else {
				defined[xref] = n
				kind[xref] = tag
			}
		}
		// Where the line stands: its record, and the line it hangs below
		// ("" after a level jump, which was reported above).
		parent := ""
		if level > 0 && level <= len(path) {
			parent = path[level-1]
		}
		for len(path) < level {
			path = append(path, "")
		}
		path = append(path[:level], tag)
		if level == 0 {
			record, links = tag, map[string]int{}
		}
		isPointer := pointerRE.MatchString(value)
		switch {
		case level == 0 && isPointer:
			add(n, "POINTER_WHERE_TEXT_BELONGS", "record line %s has a pointer as its value", tag)
		case level == 0 && xref != "" && value != "" && noValue[tag]:
			add(n, "RECORD_WITH_VALUE", "the line of a %s record has a value: %q", tag, clip(value))
		case level == 0:
		case isPointer && pointsTo[tag] == "":
			add(n, "POINTER_WHERE_TEXT_BELONGS", "%s has a pointer as its value: %s", tag, value)
		case !isPointer && mustPoint[tag]:
			add(n, "POINTER_EXPECTED", "%s needs a pointer to a record, not %q", tag, clip(value))
		}
		if group := linkGroup[tag]; level == 1 && isPointer && group != "" {
			key := group + " " + value
			if first, dup := links[key]; dup {
				add(n, "DUPLICATE_LINK", "%s %s: this record has the same link on line %d already", tag, value, first)
			} else {
				links[key] = n
			}
		}
		switch {
		case level == 1 && record == "INDI" && tag == "NAME":
			if c := strings.Count(value, "/"); c != 0 && c != 2 {
				add(n, "BAD_NAME_SLASHES", "%d slashes in a name (the surname stands between two, or there is none): %q", c, clip(value))
			}
		case level == 1 && record == "INDI" && tag == "SEX":
			if value != "M" && value != "F" && value != "U" {
				add(n, "BAD_SEX", "SEX is %q (M, F or U)", clip(value))
			}
		case level == 2 && record == "HEAD" && parent == "GEDC" && tag == "VERS":
			if value != "5.5.1" {
				add(n, "BAD_GEDCOM_VERSION", "GEDC.VERS is %q, not 5.5.1", clip(value))
			}
		case tag == "_PRIM":
			if parent != "OBJE" || (value != "Y" && value != "N") {
				add(n, "MISPLACED_PRIM", "_PRIM stands below an OBJE and is Y or N: %q below %q", clip(value), parent)
			}
		case level == 1 && record == "INDI" && tag == "_UID":
			if first, dup := uids[value]; dup {
				add(n, "DUPLICATE_UID", "_UID %s is on line %d already", clip(value), first)
			} else {
				uids[value] = n
			}
		}
		if level == 0 && xref == "" && tag != "HEAD" && tag != "TRLR" {
			add(n, "RECORD_WITHOUT_XREF", "record %s has no xref", tag)
		}
		if (tag == "HEAD" || tag == "TRLR") && (level != 0 || xref != "" || value != "") {
			add(n, "BAD_HEAD_OR_TRLR", "%q", clip(raw))
		}
		if strings.HasPrefix(tag, "_") && !allow[tag] {
			add(n, "CUSTOM_TAG_NOT_ALLOWED", "%s is not on the allow-list", tag)
		}
		if isPointer {
			pointers = append(pointers, pointer{n, tag, strings.Trim(value, "@")})
		} else {
			// Outside a pointer every @ must be doubled. (The application
			// writes no @#D...@ calendar escapes.)
			if strings.Contains(strings.ReplaceAll(value, "@@", ""), "@") {
				add(n, "SINGLE_AT_SIGN", "an @ that is neither doubled nor part of a pointer: %q", clip(value))
			}
		}
	}
	for _, p := range pointers {
		if _, ok := defined[p.to]; !ok {
			add(p.line, "DANGLING_POINTER", "@%s@ points to no record of the file", p.to)
			continue
		}
		if want := pointsTo[p.tag]; want != "" && kind[p.to] != want {
			add(p.line, "POINTER_TO_WRONG_RECORD", "%s @%s@ points to a %s record, not to a %s", p.tag, p.to, kind[p.to], want)
		}
	}
	if lines[0] != "0 HEAD" {
		add(1, "HEAD_NOT_FIRST", "the first line is %q", clip(lines[0]))
	}
	if lines[len(lines)-1] != "0 TRLR" {
		add(len(lines), "TRLR_NOT_LAST", "the last line is %q", clip(lines[len(lines)-1]))
	}
	for i, raw := range lines {
		if raw == "0 HEAD" && i != 0 {
			add(i+1, "SECOND_HEAD", "a second HEAD record")
		}
		if raw == "0 TRLR" && i != len(lines)-1 {
			add(i+1, "SECOND_TRLR", "a TRLR record before the end")
		}
	}
	return out
}

func clip(s string) string {
	if len(s) <= 80 {
		return s
	}
	cut := 80
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// registry returns the library's custom-tag registry holding exactly the
// allow-listed tags, each allowed anywhere and with any value.
func registry(allow map[string]bool) (*validator.TagRegistry, error) {
	r := validator.NewTagRegistry()
	for tag := range allow {
		if err := r.Register(tag, validator.TagDefinition{Description: "allow-listed"}); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// checkLibrary runs stages 2 to 4.
func checkLibrary(data []byte, allow map[string]bool) ([]Finding, map[string]int, error) {
	var out []Finding

	// 2. Strict decode.
	if _, err := decoder.DecodeWithOptions(bytes.NewReader(data), &decoder.DecodeOptions{StrictMode: true}); err != nil {
		out = append(out, Finding{Stage: "strict-decode", Code: "DECODE_FAILED", Text: err.Error()})
	}

	// 3. Lenient decode: nothing to recover from, nothing unknown.
	res, err := decoder.DecodeWithDiagnostics(bytes.NewReader(data), &decoder.DecodeOptions{MaxDiagnostics: decoder.UnlimitedDiagnostics})
	if err != nil {
		out = append(out, Finding{Stage: "decode", Code: "DECODE_FAILED", Text: err.Error()})
		return out, nil, nil
	}
	for _, d := range res.Diagnostics {
		out = append(out, Finding{Stage: "decode", Line: d.Line, Code: d.Code, Text: d.Severity.String() + ": " + d.Message})
	}
	if res.Document == nil {
		out = append(out, Finding{Stage: "decode", Code: "NO_DOCUMENT", Text: "the decoder returned no document"})
		return out, nil, nil
	}

	// 4. Validator: everything, grammar included, strictest level.
	reg, err := registry(allow)
	if err != nil {
		return nil, nil, err
	}
	v := validator.NewWithOptions(&validator.ValidateOptions{
		Strictness:         validator.StrictnessStrict,
		CheckGrammar:       true,
		CheckEntityTags:    true,
		TagRegistry:        reg,
		ValidateCustomTags: true,
	})
	skipped := map[string]int{}
	content := map[string]bool{}
	for _, c := range contentCodes {
		content[c] = true
	}
	for _, issue := range v.ValidateAll(res.Document) {
		if content[issue.Code] {
			skipped[issue.Code]++
			continue
		}
		out = append(out, Finding{
			Stage: "validate", Line: issue.LineNumber, Code: issue.Code,
			Text: issue.Severity.String() + ": " + issue.Message + xrefNote(issue.RecordXRef),
		})
	}
	return out, skipped, nil
}

func xrefNote(xref string) string {
	if xref == "" {
		return ""
	}
	return " (" + xref + ")"
}

// Check runs every stage on one file's bytes. skipped counts the content
// findings that were left out, by code.
func Check(data []byte, allow map[string]bool) (findings []Finding, skipped map[string]int, err error) {
	findings = checkForm(data, allow)
	lib, skipped, err := checkLibrary(data, allow)
	if err != nil {
		return nil, nil, err
	}
	return append(findings, lib...), skipped, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gedvalidate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	allowFlag := fs.String("allow", "_UID,_PRIM", "comma-separated custom tags that may appear")
	verbose := fs.Bool("v", false, "also list the content findings that were left out")
	max := fs.Int("max", 40, "findings printed per file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: gedvalidate [-allow _UID,_PRIM] [-v] file.ged ...")
		return 2
	}
	allow := map[string]bool{}
	for _, tag := range strings.Split(*allowFlag, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			allow[tag] = true
		}
	}
	failed := 0
	for _, name := range fs.Args() {
		data, err := os.ReadFile(name)
		if err != nil {
			fmt.Fprintf(stderr, "gedvalidate: %v\n", err)
			failed++
			continue
		}
		findings, skipped, err := Check(data, allow)
		if err != nil {
			fmt.Fprintf(stderr, "gedvalidate: %s: %v\n", name, err)
			failed++
			continue
		}
		lines := bytes.Count(data, []byte("\n"))
		if len(findings) == 0 {
			fmt.Fprintf(stdout, "ok    %s (%d lines, %d bytes): 0 errors%s\n", name, lines, len(data), skippedNote(skipped, *verbose))
			continue
		}
		failed++
		fmt.Fprintf(stdout, "FAIL  %s (%d lines, %d bytes): %d findings\n", name, lines, len(data), len(findings))
		for i, f := range findings {
			if i == *max {
				fmt.Fprintf(stdout, "      ... and %d more\n", len(findings)-i)
				break
			}
			fmt.Fprintf(stdout, "      %s\n", f)
		}
	}
	if failed > 0 {
		fmt.Fprintf(stdout, "gedvalidate: %d of %d files failed\n", failed, fs.NArg())
		return 1
	}
	fmt.Fprintf(stdout, "gedvalidate: %d files, all valid GEDCOM 5.5.1 (custom tags allowed: %s)\n", fs.NArg(), *allowFlag)
	return 0
}

func skippedNote(skipped map[string]int, verbose bool) string {
	if len(skipped) == 0 {
		return ""
	}
	total := 0
	codes := make([]string, 0, len(skipped))
	for code, n := range skipped {
		total += n
		codes = append(codes, fmt.Sprintf("%s=%d", code, n))
	}
	if !verbose {
		return fmt.Sprintf("; %d content findings not counted", total)
	}
	sort.Strings(codes)
	return "; content findings not counted: " + strings.Join(codes, " ")
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
