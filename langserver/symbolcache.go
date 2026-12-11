package langserver

// The symbol cache stores what was extracted from the scripts of a .src file, so
// that unchanged scripts do not have to be read and parsed again.
//
// There is one cache file per .src file. It is read completely on load, as all
// symbols are held in memory anyway. An entry is used if the modification time
// and size of its script are unchanged. Everything in an entry only depends on
// the content of that one script (calls are checked after loading, see
// ResolvePendingCalls).

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"github.com/kirides/DaedalusLanguageServer/daedalus/symbol"
)

const (
	cacheMagic = "DLSCACHE"
	// cacheFormat must be changed when the encoding below changes
	cacheFormat = "1"
)

// cacheBuildID identifies the running program. A different build may extract
// different things from the same script, so it must not use the same cache.
// It is empty if the build can not be identified.
var cacheBuildID = sync.OnceValue(func() string {
	if exe, err := os.Executable(); err == nil {
		if stat, err := os.Stat(exe); err == nil {
			return fmt.Sprintf("%d-%d", stat.Size(), stat.ModTime().UnixNano())
		}
	}
	// wasip1 has no os.Executable
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	revision, clean := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			clean = s.Value == "false"
		}
	}
	if !clean {
		return ""
	}
	return revision
})

// defaultCacheDir returns the directory of the symbol caches, or "" if there is none.
func defaultCacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "DaedalusLanguageServer")
}

type cacheEntry struct {
	modTime int64
	size    int64
	data    string // the encoded ParseResult, empty if it can not be cached
}

func (e cacheEntry) matches(stat fs.FileInfo) bool {
	return e.modTime == stat.ModTime().UnixNano() && e.size == stat.Size()
}

type symbolCache struct {
	file   string
	header string
	// entries by path of the script
	entries map[string]cacheEntry
}

// openSymbolCache loads the cache of srcFile. It returns an empty cache if there
// is none or it is unusable.
func openSymbolCache(dir, srcFile, fileEncoding string) (*symbolCache, error) {
	build := cacheBuildID()
	if build == "" {
		return nil, errors.New("unable to identify the build of the server")
	}
	if abs, err := filepath.Abs(srcFile); err == nil {
		srcFile = abs
	}
	hash := sha256.Sum256([]byte(srcFile))

	header := &encoder{}
	header.str(cacheMagic)
	header.str(cacheFormat)
	header.str(build)
	header.str(fileEncoding)

	c := &symbolCache{
		file:    filepath.Join(dir, hex.EncodeToString(hash[:12])+".cache"),
		header:  string(header.b),
		entries: map[string]cacheEntry{},
	}
	c.load()
	return c, nil
}

func (c *symbolCache) load() {
	raw, err := os.ReadFile(c.file)
	if err != nil || len(raw) < len(c.header)+4 || string(raw[:len(c.header)]) != c.header {
		return
	}
	body, checksum := raw[:len(raw)-4], binary.LittleEndian.Uint32(raw[len(raw)-4:])
	if crc32.ChecksumIEEE(body) != checksum {
		return
	}

	// decoded strings are slices of this one, so there are few allocations
	d := &decoder{s: string(body[len(c.header):])}
	n := d.count()
	entries := make(map[string]cacheEntry, n)
	for i := 0; i < n; i++ {
		path := d.str()
		entries[path] = cacheEntry{modTime: d.int64(), size: d.int64(), data: d.str()}
	}
	if d.err == nil {
		c.entries = entries
	}
}

// store replaces the cache with the given entries.
func (c *symbolCache) store(entries map[string]cacheEntry) error {
	size := len(c.header) + 16
	for path, v := range entries {
		size += len(path) + len(v.data) + 32
	}
	e := &encoder{b: make([]byte, 0, size)}
	e.b = append(e.b, c.header...)
	e.int(len(entries))
	for path, v := range entries {
		e.str(path)
		e.int64(v.modTime)
		e.int64(v.size)
		e.str(v.data)
	}
	e.b = binary.LittleEndian.AppendUint32(e.b, crc32.ChecksumIEEE(e.b))

	dir := filepath.Dir(c.file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// other instances of the server may read the cache at any time
	tmp, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(e.b)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), c.file)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// encoding of a ParseResult

const (
	kindVariable byte = iota + 1
	kindArrayVariable
	kindConstant
	kindConstantArray
)

// encodeParseResult serializes a freshly parsed result, i.e. before
// ResolvePendingCalls. It reports false if the result can not be cached.
//
// The source of all symbols is that of the result, so it is not stored.
func encodeParseResult(r *ParseResult) (string, bool) {
	// namespaces (zParserExtender) reference their parents, they are not worth the effort
	if len(r.Namespaces) > 0 {
		return "", false
	}
	e := &encoder{b: make([]byte, 0, 1024)}

	e.int(len(r.GlobalVariables))
	for k, v := range r.GlobalVariables {
		e.str(k)
		e.symbol(v)
	}
	e.int(len(r.GlobalConstants))
	for k, v := range r.GlobalConstants {
		e.str(k)
		e.symbol(v)
	}
	e.int(len(r.Functions))
	for k, v := range r.Functions {
		e.str(k)
		e.base(v)
		e.str(v.ReturnType)
		e.definition(v.BodyDefinition)
		e.sliceLen(len(v.Parameters), v.Parameters == nil)
		for _, p := range v.Parameters {
			e.variable(p)
		}
		e.symbols(v.LocalVariables)
	}
	e.int(len(r.Classes))
	for k, v := range r.Classes {
		e.str(k)
		e.base(v)
		e.definition(v.BodyDefinition)
		e.symbols(v.Fields)
	}
	e.protoTypesOrInstances(r.Prototypes)
	e.protoTypesOrInstances(r.Instances)

	e.sliceLen(len(r.SyntaxErrors), r.SyntaxErrors == nil)
	for _, v := range r.SyntaxErrors {
		e.int(v.Line)
		e.int(v.Column)
		e.str(v.ErrorCode.Code)
		e.str(v.ErrorCode.Description)
		e.int(int(v.ErrorCode.Severity))
	}
	e.sliceLen(len(r.pendingCalls), r.pendingCalls == nil)
	for _, v := range r.pendingCalls {
		e.str(v.name)
		e.int(int(v.args))
		e.int(int(v.line))
		e.int(int(v.col))
	}

	if e.unsupported {
		return "", false
	}
	return string(e.b), true
}

// decodeParseResult is the reverse of encodeParseResult.
// The caller has to set lastModifiedAt.
func decodeParseResult(source, data string) (*ParseResult, error) {
	d := &decoder{s: data, source: source}
	r := &ParseResult{Source: source, Namespaces: map[string]symbol.Namespace{}}

	n := d.count()
	r.GlobalVariables = make(map[string]symbol.Symbol, n)
	for i := 0; i < n; i++ {
		k := d.str()
		r.GlobalVariables[k] = d.symbol()
	}
	n = d.count()
	r.GlobalConstants = make(map[string]symbol.Symbol, n)
	for i := 0; i < n; i++ {
		k := d.str()
		r.GlobalConstants[k] = d.symbol()
	}
	n = d.count()
	r.Functions = make(map[string]symbol.Function, n)
	for i := 0; i < n; i++ {
		k := d.str()
		name, doc, def := d.base()
		returnType, body := d.str(), d.definition()
		var params []symbol.Variable
		if np, ok := d.sliceLen(); ok {
			params = make([]symbol.Variable, np)
			for j := range params {
				params[j] = d.variable()
			}
		}
		r.Functions[k] = symbol.NewFunction(name, source, doc, def, returnType, body, params, d.symbols())
	}
	n = d.count()
	r.Classes = make(map[string]symbol.Class, n)
	for i := 0; i < n; i++ {
		k := d.str()
		name, doc, def := d.base()
		body := d.definition()
		r.Classes[k] = symbol.NewClass(name, source, doc, def, body, d.symbols())
	}
	r.Prototypes = d.protoTypesOrInstances()
	r.Instances = d.protoTypesOrInstances()

	if n, ok := d.sliceLen(); ok {
		r.SyntaxErrors = make([]SyntaxError, n)
		for i := range r.SyntaxErrors {
			line, col := d.int(), d.int()
			code, desc := d.str(), d.str()
			r.SyntaxErrors[i] = NewSyntaxError(line, col, NewSyntaxErrorCode(code, desc, ErrorSeverity(d.int())))
		}
	}
	if n, ok := d.sliceLen(); ok {
		r.pendingCalls = make([]pendingCall, n)
		for i := range r.pendingCalls {
			r.pendingCalls[i] = pendingCall{name: d.str(), args: int32(d.int()), line: int32(d.int()), col: int32(d.int())}
		}
	}

	if d.err == nil && len(d.s) != 0 {
		d.fail()
	}
	return r, d.err
}

type encoder struct {
	b           []byte
	unsupported bool
}

func (e *encoder) int64(v int64) { e.b = binary.AppendVarint(e.b, v) }
func (e *encoder) int(v int)     { e.int64(int64(v)) }

func (e *encoder) str(v string) {
	e.int(len(v))
	e.b = append(e.b, v...)
}

// sliceLen keeps the difference between nil and empty slices.
func (e *encoder) sliceLen(n int, isNil bool) {
	if isNil {
		e.int(0)
		return
	}
	e.int(n + 1)
}

func (e *encoder) definition(v symbol.Definition) {
	e.int(v.Start.Line)
	e.int(v.Start.Column)
	e.int(v.End.Line)
	e.int(v.End.Column)
}

func (e *encoder) base(v symbol.Symbol) {
	e.str(v.Name())
	e.str(v.Documentation())
	e.definition(v.Definition())
}

func (e *encoder) variable(v symbol.Variable) {
	e.base(v)
	e.str(v.Type)
}

func (e *encoder) constant(v symbol.Constant) {
	e.variable(v.Variable)
	e.str(v.Value)
}

func (e *encoder) symbol(s symbol.Symbol) {
	switch v := s.(type) {
	case symbol.Variable:
		e.b = append(e.b, kindVariable)
		e.variable(v)
	case symbol.ArrayVariable:
		e.b = append(e.b, kindArrayVariable)
		e.base(v)
		e.str(v.Type)
		e.str(v.ArraySizeText)
	case symbol.Constant:
		e.b = append(e.b, kindConstant)
		e.constant(v)
	case symbol.ConstantArray:
		e.b = append(e.b, kindConstantArray)
		e.variable(v.Variable)
		e.str(v.Value)
		e.str(v.ArraySizeText)
		e.sliceLen(len(v.Elements), v.Elements == nil)
		for _, el := range v.Elements {
			e.str(el.Value)
			e.definition(el.Definition)
		}
	default:
		e.unsupported = true
	}
}

func (e *encoder) symbols(v []symbol.Symbol) {
	e.sliceLen(len(v), v == nil)
	for _, s := range v {
		e.symbol(s)
	}
}

func (e *encoder) protoTypesOrInstances(m map[string]symbol.ProtoTypeOrInstance) {
	e.int(len(m))
	for k, v := range m {
		e.str(k)
		e.base(v)
		e.str(v.Parent)
		e.definition(v.BodyDefinition)
		if v.IsInstance {
			e.int(1)
		} else {
			e.int(0)
		}
		e.sliceLen(len(v.Fields), v.Fields == nil)
		for _, f := range v.Fields {
			e.constant(f)
		}
	}
}

var errCorruptCache = errors.New("corrupt cache entry")

// decoder reads what encoder has written. After an error it only returns zero values.
type decoder struct {
	s      string
	source string
	err    error
}

func (d *decoder) fail() {
	d.err = errCorruptCache
	d.s = ""
}

func (d *decoder) byte() byte {
	if len(d.s) == 0 {
		d.fail()
		return 0
	}
	v := d.s[0]
	d.s = d.s[1:]
	return v
}

func (d *decoder) int64() int64 {
	var u uint64
	for shift := 0; shift < 64; shift += 7 {
		b := d.byte()
		u |= uint64(b&0x7f) << shift
		if b < 0x80 {
			// zig-zag, as written by binary.AppendVarint
			return int64(u>>1) ^ -int64(u&1)
		}
	}
	d.fail()
	return 0
}

func (d *decoder) int() int { return int(d.int64()) }

// count reads a number of elements, each of which takes at least one byte.
func (d *decoder) count() int {
	n := d.int()
	if n < 0 || n > len(d.s) {
		d.fail()
		return 0
	}
	return n
}

func (d *decoder) sliceLen() (int, bool) {
	n := d.int()
	if n == 0 {
		return 0, false
	}
	if n < 0 || n-1 > len(d.s) {
		d.fail()
		return 0, false
	}
	return n - 1, true
}

func (d *decoder) str() string {
	n := d.count()
	v := d.s[:n]
	d.s = d.s[n:]
	return v
}

func (d *decoder) definition() symbol.Definition {
	return symbol.NewDefinition(d.int(), d.int(), d.int(), d.int())
}

func (d *decoder) base() (name, doc string, def symbol.Definition) {
	return d.str(), d.str(), d.definition()
}

func (d *decoder) variable() symbol.Variable {
	name, doc, def := d.base()
	return symbol.NewVariable(name, d.str(), d.source, doc, def)
}

func (d *decoder) constant() symbol.Constant {
	v := d.variable()
	return symbol.Constant{Variable: v, Value: d.str()}
}

func (d *decoder) symbol() symbol.Symbol {
	switch d.byte() {
	case kindVariable:
		return d.variable()
	case kindArrayVariable:
		name, doc, def := d.base()
		typ, size := d.str(), d.str()
		return symbol.NewArrayVariable(name, typ, size, d.source, doc, def)
	case kindConstant:
		return d.constant()
	case kindConstantArray:
		v := d.variable()
		value, size := d.str(), d.str()
		var elements []symbol.ArrayElement
		if n, ok := d.sliceLen(); ok {
			elements = make([]symbol.ArrayElement, n)
			for i := range elements {
				el := d.str()
				elements[i] = symbol.NewArrayElement(el, d.definition())
			}
		}
		return symbol.ConstantArray{Variable: v, Value: value, ArraySizeText: size, Elements: elements}
	}
	d.fail()
	return nil
}

func (d *decoder) symbols() []symbol.Symbol {
	n, ok := d.sliceLen()
	if !ok {
		return nil
	}
	v := make([]symbol.Symbol, n)
	for i := range v {
		v[i] = d.symbol()
	}
	return v
}

func (d *decoder) protoTypesOrInstances() map[string]symbol.ProtoTypeOrInstance {
	n := d.count()
	m := make(map[string]symbol.ProtoTypeOrInstance, n)
	for i := 0; i < n; i++ {
		k := d.str()
		name, doc, def := d.base()
		parent, body := d.str(), d.definition()
		v := symbol.NewPrototypeOrInstance(name, parent, d.source, doc, def, body, d.int() == 1)
		if nf, ok := d.sliceLen(); ok {
			v.Fields = make([]symbol.Constant, nf)
			for j := range v.Fields {
				v.Fields[j] = d.constant()
			}
		}
		m[k] = v
	}
	return m
}
