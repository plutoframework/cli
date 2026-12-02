package project

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// deliveryDocTerms are what the seam documentation must explain.
var deliveryDocTerms = []string{
	"[[deliveries]]",
	"max_attempts",
	"Notify",
	"ARCH614",
	"ARCH610",
	"plaintext",
	"retention",
	"scopetest.Queued",
	"at least once",
	"attempt.Key",
	"sealing",
}

// claimsExactlyOnce matches an affirmative exactly-once claim: the phrase
// not preceded by "not", "never" or "no" within the same sentence.
var claimsExactlyOnce = regexp.MustCompile(
	`(?i)exactly[- ]once`,
)

func assertNoExactlyOnceClaim(t *testing.T, name, text string) {
	t.Helper()

	for _, match := range claimsExactlyOnce.FindAllStringIndex(text, -1) {
		start := strings.LastIndexAny(text[:match[0]], ".\n") + 1
		sentence := strings.ToLower(text[start:match[0]])

		if !strings.Contains(sentence, "not") &&
			!strings.Contains(sentence, "never") &&
			!strings.Contains(sentence, "no ") {
			t.Errorf("%s claims exactly-once delivery: %q", name,
				strings.TrimSpace(text[start:match[1]]))
		}
	}
}

func TestDeliveryDocumentationCoversTheSeam(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "CANDIDATE.md"))
	if err != nil {
		t.Fatal(err)
	}

	candidate := string(data)

	start := strings.Index(candidate, "## Outbound deliveries")
	end := strings.Index(candidate, "## Device authorization")

	if start < 0 || end < start {
		t.Fatal("CANDIDATE.md has no Outbound deliveries section")
	}

	section := candidate[start:end]

	for _, term := range append(
		append([]string{}, deliveryDocTerms...),
		"Sender role boundary",
		"Sealed at rest",
		"secrets",
		"SEAL_KEY",
		"ErrDeliverySeal",
	) {
		if !strings.Contains(
			strings.ToLower(section),
			strings.ToLower(term),
		) {
			t.Errorf("CANDIDATE.md delivery section lacks %q", term)
		}
	}

	assertNoExactlyOnceClaim(t, "CANDIDATE.md", section)
}

func TestDeliveryAgentGuideDescribesTheSeam(t *testing.T) {
	documents, err := Documents(deliveryFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	guide := string(documents["AGENTS.md"])

	for _, term := range []string{
		"[[deliveries]]",
		"Notify<Name>",
		"ARCH614",
		"ARCH610",
		"at least once",
		"plaintext",
		"prune",
		"scopetest.Queued",
		"secrets",
		"SEAL_KEY",
		"seals them",
	} {
		if !strings.Contains(guide, term) {
			t.Errorf("AGENTS.md lacks %q", term)
		}
	}

	assertNoExactlyOnceClaim(t, "AGENTS.md", guide)

	readme := string(documents["README.md"])
	if !strings.Contains(readme, "DELIVERY_<UPPER_NAME>") {
		t.Error("README.md does not name the delivery settings")
	}
}
