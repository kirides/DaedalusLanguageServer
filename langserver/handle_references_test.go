package langserver

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"

	lsp "github.com/kirides/DaedalusLanguageServer/protocol"
)

// Documents are added while a project is loading, which must not disturb a
// search for references running at the same time.
func TestReferencesWhileDocumentsChange(t *testing.T) {
	m := newParseResultsManager(nopLogger{})
	ws := &LspWorkspace{bufferManager: NewBufferManager(), parsedDocuments: m, logger: nopLogger{}}

	const content = "func void Target() {};\nfunc void Caller() { Target(); };\n"
	doc := uriToFilename("file:///c:/a.d")
	ws.bufferManager.UpdateBuffer(doc, content)
	m.Update(doc, content)
	for i := 0; i < 200; i++ {
		m.Update(fmt.Sprintf("missing%d.d", i), "")
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			m.Update(fmt.Sprintf("new%d.d", i%500), "")
			runtime.Gosched()
		}
	}()

	for i := 0; i < 20; i++ {
		params := lsp.ReferenceParams{TextDocumentPositionParams: lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: "file:///c:/a.d"},
			Position:     lsp.Position{Line: 0, Character: 12},
		}}
		for range ws.getAllReferences(context.Background(), params) {
		}
	}
	close(stop)
	wg.Wait()
}
