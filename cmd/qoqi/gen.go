package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowgen"
	"github.com/qoqiflow/qoqi/internal/program"
)

// flowGen is qoqi gen: what an application in another language
// needs to carry out the steps of its queues, written from the program.
func flowGen(language, program string, options map[string]string) {
	file := sourceFile(program, flowUsage)
	result := compileSource(file)
	schema := flowd.SchemaOf(file, result.AST, nil)

	shapes, err := stepShapes(schema, result.Program.Manifest)
	if err != nil {
		fatal(err)
	}
	o := flowgen.Options{Source: filepath.Base(file), Queue: options["queue"], Namespace: options["namespace"], From: options["from"], Shapes: shapes}

	var out []byte
	switch language {
	case "go":
		out, err = flowgen.Go(schema, options["package"], o)
	case "php":
		// A file for each class, as PSR-4 loads them, in the folder given
		dir := options["out"]
		if dir == "" {
			fatal(fmt.Errorf("qoqi gen php writes a file for each class: --out src/Flow"))
		}
		files, err := flowgen.PHP(schema, o)
		if err != nil {
			fatal(err)
		}
		writeFiles(dir, files)
		return
	case "ts":
		out, err = flowgen.TS(schema, o)
	default:
		err = fmt.Errorf("qoqi gen writes for go, php or ts; not %s", language)
	}
	if err != nil {
		fatal(err)
	}
	os.Stdout.Write(out)
}

// stepShapes are the shapes of the steps of the queues, as the daemon
// sends them: each name and its signature, read from the bytecode as
// flowrt.StepsOf reads them. A step of a queue is always compiled, called
// or not; one the program has not is said, rather than written without
// its shape.
func stepShapes(schema *flowd.Schema, manifest *program.Manifest) (map[string]string, error) {
	shapes := map[string]string{}
	for _, step := range schema.Steps {
		if step.Queue == "" {
			continue
		}
		fn := manifest.Function(step.Name)
		if step.Open {
			// The step made for the queue as its carrier
			fn = manifest.Function(step.Name + program.QueueCopySuffix)
		}
		if fn == nil {
			return nil, fmt.Errorf("the step %s by %s is not in the program: its shape cannot be written", step.Name, step.Queue)
		}
		name := step.Name[strings.LastIndex(step.Name, ".")+1:]
		signature := fn.Signature
		if step.Open {
			signature = program.WithoutCarrier(signature)
		}
		shapes[name] = program.StepShape(name, signature)
	}
	return shapes, nil
}

// writeFiles writes the files given under a folder, and takes away the
// files of an earlier run that are no longer written: a class gone from
// the program is gone from the folder.
func writeFiles(dir string, files map[string]string) {
	marker := "Written by qoqi gen"
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if _, kept := files[filepath.ToSlash(rel)]; !kept {
			if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), marker) {
				os.Remove(path)
			}
		}
		return nil
	})
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			fatal(err)
		}
	}
}
