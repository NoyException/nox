package content

import "testing"

func TestApproxPromptTokenCost_NonTextPartsAreNotEstimatedBySummaryLength(t *testing.T) {
	image := ImagePart("asset-vision-crop", "image/png", "auto", "")
	file := FilePart("asset-spec-pdf", "application/pdf", "spec.pdf")

	imageSummaryCost := len(PartsSummary([]Part{image})) / 4
	fileSummaryCost := len(PartsSummary([]Part{file})) / 4

	if got := ApproxPromptTokenCost([]Part{image}); got <= imageSummaryCost {
		t.Fatalf("image prompt cost = %d, want > summary-derived cost %d", got, imageSummaryCost)
	}
	if got := ApproxPromptTokenCost([]Part{file}); got <= fileSummaryCost {
		t.Fatalf("file prompt cost = %d, want > summary-derived cost %d", got, fileSummaryCost)
	}
}

func TestPartsSummary_InlinesNonTextPartsBetweenTextSegments(t *testing.T) {
	parts := []Part{
		TextPart("请看 "),
		FilePart("asset-spec-pdf", "application/pdf", "spec.pdf"),
		TextPart(" 然后继续"),
	}

	if got := PartsSummary(parts); got != "请看 [file:spec.pdf] 然后继续" {
		t.Fatalf("summary=%q", got)
	}
}
