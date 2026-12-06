package app

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// These tests keep the documentation in step with the code: change an
// option, and they fail until README.md and llms.txt say the same thing.

func optionsSection() string {
	return Usage[strings.Index(Usage, "Options:"):]
}

func TestReadmeOptionsMatchHelp(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	const start, end = "<!-- options:start -->\n```\n", "```\n<!-- options:end -->"
	s := string(readme)
	i, j := strings.Index(s, start), strings.Index(s, end)
	if i < 0 || j < i {
		t.Fatal("README.md lacks the options:start / options:end block")
	}
	if got, want := s[i+len(start):j], optionsSection(); got != want {
		t.Errorf("README.md options block is out of date.\n got:\n%s\nwant (the --help text):\n%s", got, want)
	}
}

func TestLlmsTxtMentionsEveryOption(t *testing.T) {
	llms, err := os.ReadFile("../../llms.txt")
	if err != nil {
		t.Fatal(err)
	}
	names := regexp.MustCompile(`(?m)^  (--[a-z-]+)`).FindAllStringSubmatch(optionsSection(), -1)
	if len(names) < 5 {
		t.Fatalf("found only %d options in --help", len(names))
	}
	for _, m := range names {
		if !strings.Contains(string(llms), "`"+m[1]) {
			t.Errorf("llms.txt does not mention %s", m[1])
		}
	}
}

// Every option ParseOptions accepts must appear in --help.
func TestHelpListsEveryAcceptedOption(t *testing.T) {
	for _, args := range [][]string{{"--client-id", "x"}, {"--poll-interval", "500"}, {"--once"}, {"--version"}, {"--help"}} {
		if _, err := ParseOptions(args, func(string) string { return "" }); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(optionsSection(), "  "+args[0]+" ") {
			t.Errorf("--help does not list %s", args[0])
		}
	}
}
