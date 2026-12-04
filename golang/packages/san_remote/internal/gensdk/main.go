// Command gensdk writes remote_gen.go, the typed client SDK's wrapper of
// RemoteService: one type, one method per unary RPC, read from the
// generated connect clients under gen/ (a server-streaming RPC's method
// returns a *ServerStream). Run it from the package root with `go
// generate` (client.go has the directive) after a proto changes, so a new
// RPC gets its wrapper without hand work. San Remote Apps has its own copy
// for the site services, built on Call and Stream.
//
// BrowserService is left out: it is the extension's side of the hub, not
// something a Go program calls. So are worker services (generated for the
// extension too, under extension/src/gen): Go calls them at the hub with
// san_remote.Worker, not through Client (docs/worker-services.md).
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const module = "github.com/wargasipil/san_remote"

type method struct {
	name, doc, req, res string
	// stream: a server-streaming RPC, whose wrapper gives a *ServerStream.
	stream bool
}

type service struct {
	name      string // ThreadsService
	short     string // Threads
	pbAlias   string // threadsv1
	pbPath    string
	connAlias string // threadsv1connect
	connPath  string
	methods   []method
}

func main() {
	var svcs []service
	err := filepath.WalkDir("gen", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".connect.go") || workerService(p) {
			return nil
		}
		s, err := parse(p)
		if err != nil {
			return err
		}
		svcs = append(svcs, s...)
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	sort.Slice(svcs, func(i, j int) bool { return svcs[i].short < svcs[j].short })
	src, err := format.Source(render(svcs))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("remote_gen.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
	n := 0
	for _, s := range svcs {
		n += len(s.methods)
	}
	fmt.Printf("remote_gen.go: %d services, %d methods\n", len(svcs), n)
}

// workerService says whether the connect file p (gen/<pkg path>/<x>connect/
// <f>.connect.go) is a worker service's: its package is generated for the
// extension too. RemoteService (san/remote/v1) is the one service both have
// that Client calls.
func workerService(p string) bool {
	rel, err := filepath.Rel("gen", filepath.Dir(filepath.Dir(p)))
	if err != nil || filepath.ToSlash(rel) == "san/remote/v1" {
		return false
	}
	_, err = os.Stat(filepath.Join("extension", "src", "gen", rel))
	return err == nil
}

func parse(p string) ([]service, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	dir := filepath.ToSlash(filepath.Dir(p))
	connPath := module + "/" + dir
	pbPath := path.Dir(connPath)
	pbAlias := path.Base(path.Dir(pbPath)) + path.Base(pbPath)
	// The connect file imports its messages under some name (v1).
	var pbLocal string
	for _, im := range f.Imports {
		if strings.Trim(im.Path.Value, `"`) == pbPath {
			pbLocal = path.Base(pbPath)
			if im.Name != nil {
				pbLocal = im.Name.Name
			}
		}
	}
	var out []service
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts := spec.(*ast.TypeSpec)
			it, ok := ts.Type.(*ast.InterfaceType)
			if !ok || !strings.HasSuffix(ts.Name.Name, "ServiceClient") {
				continue
			}
			name := strings.TrimSuffix(ts.Name.Name, "Client")
			if name == "BrowserService" {
				continue
			}
			s := service{
				name:      name,
				short:     strings.TrimSuffix(name, "Service"),
				pbAlias:   pbAlias,
				pbPath:    pbPath,
				connAlias: f.Name.Name,
				connPath:  connPath,
			}
			for _, m := range it.Methods.List {
				ft, ok := m.Type.(*ast.FuncType)
				if !ok || len(m.Names) != 1 || ft.Results == nil || len(ft.Results.List) != 2 {
					continue
				}
				req := typeArg(ft.Params.List[1].Type, "Request", pbLocal)
				res := typeArg(ft.Results.List[0].Type, "Response", pbLocal)
				stream := false
				if res == "" {
					res = typeArg(ft.Results.List[0].Type, "ServerStreamForClient", pbLocal)
					stream = res != ""
				}
				if req == "" || res == "" {
					continue // a client or bidi stream: use Raw()
				}
				doc := ""
				if m.Doc != nil {
					doc = m.Doc.Text()
				}
				s.methods = append(s.methods, method{m.Names[0].Name, doc, req, res, stream})
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// typeArg reads *connect.<want>[v1.X] and gives X.
func typeArg(e ast.Expr, want, pbLocal string) string {
	st, ok := e.(*ast.StarExpr)
	if !ok {
		return ""
	}
	ix, ok := st.X.(*ast.IndexExpr)
	if !ok {
		return ""
	}
	sel, ok := ix.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != want {
		return ""
	}
	arg, ok := ix.Index.(*ast.SelectorExpr)
	if !ok || fmt.Sprint(arg.X) != pbLocal {
		return ""
	}
	return arg.Sel.Name
}

func render(svcs []service) []byte {
	var b bytes.Buffer
	b.WriteString("// Code generated by internal/gensdk from gen/; DO NOT EDIT.\n\n")
	b.WriteString("package san_remote\n\nimport (\n\t\"context\"\n\n")
	for _, s := range svcs {
		fmt.Fprintf(&b, "\t%s %q\n\t%s %q\n", s.pbAlias, s.pbPath, s.connAlias, s.connPath)
	}
	b.WriteString(")\n\n")
	// The clients, built once by NewClient.
	b.WriteString("// clients holds the generated Connect client of every service.\ntype clients struct {\n")
	for _, s := range svcs {
		fmt.Fprintf(&b, "\t%s %s.%sClient\n", lower(s.short), s.connAlias, s.name)
	}
	b.WriteString("}\n\n")
	b.WriteString("func (c *Client) newClients() {\n")
	for _, s := range svcs {
		fmt.Fprintf(&b, "\tc.raw.%s = %s.New%sClient(c.http, c.url, c.connectOpts...)\n", lower(s.short), s.connAlias, s.name)
	}
	b.WriteString("}\n\n")
	for _, s := range svcs {
		fmt.Fprintf(&b, "// %s wraps %s: every call fills the request's browser, applies the\n// client's timeout and returns typed errors (Error).\n", s.short, s.name)
		fmt.Fprintf(&b, "type %s struct{ c *Client }\n\n", s.short)
		fmt.Fprintf(&b, "// %s gives the %s calls.\nfunc (c *Client) %s() *%s { return &%s{c} }\n\n", s.short, s.name, s.short, s.short, s.short)
		fmt.Fprintf(&b, "// Raw is the generated Connect client, for anything not wrapped here\n// (it still fills browser: the interceptor is on it).\nfunc (s *%s) Raw() %s.%sClient { return s.c.raw.%s }\n\n", s.short, s.connAlias, s.name, lower(s.short))
		for _, m := range s.methods {
			if m.doc != "" {
				for _, line := range strings.Split(strings.TrimRight(m.doc, "\n"), "\n") {
					fmt.Fprintf(&b, "// %s\n", line)
				}
			} else {
				fmt.Fprintf(&b, "// %s calls %s.%s.\n", m.name, s.name, m.name)
			}
			if m.stream {
				fmt.Fprintf(&b, "func (s *%s) %s(ctx context.Context, req *%s.%s) (*ServerStream[%s.%s], error) {\n", s.short, m.name, s.pbAlias, m.req, s.pbAlias, m.res)
				fmt.Fprintf(&b, "\treturn Stream(ctx, s.c, s.c.raw.%s.%s, req)\n}\n\n", lower(s.short), m.name)
				continue
			}
			fmt.Fprintf(&b, "func (s *%s) %s(ctx context.Context, req *%s.%s) (*%s.%s, error) {\n", s.short, m.name, s.pbAlias, m.req, s.pbAlias, m.res)
			fmt.Fprintf(&b, "\treturn Call(ctx, s.c, s.c.raw.%s.%s, req)\n}\n\n", lower(s.short), m.name)
		}
	}
	return b.Bytes()
}

func lower(s string) string {
	return strings.ToLower(s[:1]) + s[1:]
}
