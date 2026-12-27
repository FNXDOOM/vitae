package api

import (
	"context"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestStandalonePDFAvailability(t *testing.T) {
	t.Parallel()
	server := &Server{config: config.Config{Standalone: true, PDFRead: true}}
	if server.capabilities(domain.Identity{})["pdf.export"] {
		t.Fatal("export advertised without a renderer")
	}
	if err := WithPDFHTMLRenderer(func(context.Context, []byte) ([]byte, error) { return nil, nil })(server); err != nil {
		t.Fatal(err)
	}
	for _, identity := range []domain.Identity{
		{},
		{ReadOnly: true},
		{Web: true},
	} {
		if !server.capabilities(identity)["pdf.export"] {
			t.Fatalf("renderer missing for %+v", identity)
		}
	}
}
