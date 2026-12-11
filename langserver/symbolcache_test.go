package langserver

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kirides/DaedalusLanguageServer/daedalus/symbol"
)

const cacheTestScript = `
/// documented
const int MAX = 3;
const string NAMES[MAX] = { "a", "b", "c" };
var int counter;
var int values[MAX];
var string ß;

class C_Item { var int value; var string name[2]; };
prototype Proto(C_Item) { value = 1; };
instance Empty(C_Item);
instance A, B(Proto) { value = 2; name[0] = "x"; };

/// does things
func void DoIt(var int a, var C_Item b) {
	var int local;
	var int localArr[2];
	const int localConst = 1;
	const int localConstArr[1] = { 1 };
	if (a) { DoIt(1); } else { Unknown(); }
};
func int Broken() { return ; ;
`

func TestSymbolCacheRoundTrip(t *testing.T) {
	scripts, _ := loadBenchScripts(t)
	scripts = append(scripts, benchScript{"all.d", cacheTestScript})
	m := newParseResultsManager(nopLogger{})

	for _, s := range scripts {
		want := m.parseScript(s.name, s.content, time.Time{})
		data, ok := encodeParseResult(want)
		if !ok {
			t.Fatalf("%s: not cacheable", s.name)
		}
		got, err := decodeParseResult(s.name, data)
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("%s: decoded result differs\nwant %#v\ngot  %#v", s.name, want, got)
		}
		// truncated data must be rejected, not crash
		for i := 0; i < len(data); i += 1 + len(data)/200 {
			if _, err := decodeParseResult(s.name, data[:i]); err == nil {
				t.Fatalf("%s: accepted %d of %d bytes", s.name, i, len(data))
			}
		}
	}
}

// The cache encodes every field by hand. Adjust symbolcache.go (and cacheFormat)
// before changing the numbers here.
func TestSymbolCacheCoversAllFields(t *testing.T) {
	for _, c := range []struct {
		value  any
		fields int
	}{
		{ParseResult{}, 11}, {SyntaxError{}, 3}, {SyntaxErrorCode{}, 3}, {pendingCall{}, 4},
		{symbol.Function{}, 5}, {symbol.Variable{}, 2}, {symbol.ArrayVariable{}, 3}, {symbol.Constant{}, 2},
		{symbol.ConstantArray{}, 4}, {symbol.Class{}, 3}, {symbol.ProtoTypeOrInstance{}, 5},
		{symbol.ArrayElement{}, 2},
	} {
		v, fields := c.value, c.fields
		if n := reflect.TypeOf(v).NumField(); n != fields {
			t.Errorf("%T has %d fields, the cache knows %d", v, n, fields)
		}
	}
}

func TestParseSourceUsesCache(t *testing.T) {
	if cacheBuildID() == "" {
		t.Skip("no symbol cache for unidentified builds")
	}
	dir, cacheDir := t.TempDir(), t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("g.src", "a.d\nb.d\n")
	write("a.d", "func void F(var int x) {};")
	write("b.d", "func void G() { F(); }; const string s = \"\xdf\";")

	parse := func() *parseResultsManager {
		m := newParseResultsManager(nopLogger{})
		m.cacheDir = cacheDir
		if _, err := m.ParseSource(context.Background(), filepath.Join(dir, "g.src")); err != nil {
			t.Fatal(err)
		}
		return m
	}
	check := func(m *parseResultsManager, function string, errors int) {
		t.Helper()
		if _, ok := m.LookupGlobalSymbol(function, SymbolFunction); !ok {
			t.Errorf("%s not found", function)
		}
		b, err := m.Get(filepath.Join(dir, "b.d"))
		if err != nil {
			t.Fatal(err)
		}
		if len(b.SyntaxErrors) != errors {
			t.Errorf("want %d errors, got %v", errors, b.SyntaxErrors)
		}
		if s := b.GlobalConstants["S"].(symbol.Constant); s.Value != `"ß"` {
			t.Errorf("wrong encoding: %q", s.Value)
		}
	}
	cacheFile := func() string {
		files, _ := filepath.Glob(filepath.Join(cacheDir, "*"))
		if len(files) != 1 {
			t.Fatalf("want one cache file, got %v", files)
		}
		return files[0]
	}

	check(parse(), "F", 1)
	// calls are checked against the current functions, also for cached scripts
	check(parse(), "F", 1)
	write("a.d", "func void F() {}; func void H() {};")
	check(parse(), "H", 0)

	// an unreadable cache is replaced
	if err := os.WriteFile(cacheFile(), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	check(parse(), "H", 0)

	// prove that unchanged scripts are not read again
	path := filepath.Join(dir, "a.d")
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	write("a.d", "func void X() {}; func void Y() {};")
	if err := os.Chtimes(path, stat.ModTime(), stat.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(parse(), "H", 0)
}
