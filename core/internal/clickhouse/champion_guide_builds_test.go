package clickhouse

import (
	"slices"
	"testing"
)

func TestStormrazorBuildTagsAcrossItemIDs(t *testing.T) {
	for _, signature := range []string{"3097-3031", "3095-3031"} {
		if label, _ := buildVariantLabelAndTags(signature); label != "Crit" {
			t.Fatalf("Stormrazor with Infinity Edge %s labeled %q", signature, label)
		}
	}
}

func TestBuildVariantDefensiveAndBruiserTags(t *testing.T) {
	label, tags := buildVariantLabelAndTags("6665-3068")
	if label != "Tank" || slices.Contains(tags, "ap") {
		t.Fatalf("Jak'Sho and Sunfire got %q %v", label, tags)
	}
	label, tags = buildVariantLabelAndTags("6692-3071")
	if label != "AD Bruiser" || slices.Contains(tags, "lethality") {
		t.Fatalf("Eclipse and Black Cleaver got %q %v", label, tags)
	}
}
