import { useEffect, useRef, useState } from "react";
import { SkeletonBlock } from "../ui";

// CodeEditor (M2.11, TECH_STACK §20 预批的 Monaco): lazy-loaded wrapper for
// the three editing surfaces — file viewer/editor, nginx vhost editor,
// compose YAML. The dynamic import keeps monaco in its own chunk (only the
// first editor open pays for it); the editor worker handles basic services,
// language workers stay unloaded (no IntelliSense for config files — that's
// the point).

type Monaco = typeof import("monaco-editor");
type EditorInstance = import("monaco-editor").editor.IStandaloneCodeEditor;

import EditorWorker from "monaco-editor/editor/editor.worker.js?worker";

let workerConfigured = false;
function setupWorkers() {
  if (workerConfigured || typeof window === "undefined") return;
  (window as unknown as { MonacoEnvironment?: unknown }).MonacoEnvironment = {
    getWorker: () => new EditorWorker(),
  };
  workerConfigured = true;
}

let themeDefined = false;
function defineTheme(monaco: Monaco) {
  if (themeDefined) return;
  monaco.editor.defineTheme("vesper-midnight", {
    base: "vs-dark",
    inherit: true,
    rules: [
      { token: "", foreground: "F1F0F8", background: "1A1D29" },
      { token: "comment", foreground: "747C90", fontStyle: "italic" },
      { token: "keyword", foreground: "AAA2E8" },
      { token: "string", foreground: "4DBB91" },
      { token: "number", foreground: "D8A65E" },
      { token: "type", foreground: "6FA8DE" },
      { token: "variable", foreground: "F1F0F8" },
    ],
    colors: {
      "editor.background": "#1A1D29",
      "editor.foreground": "#F1F0F8",
      "editorLineNumber.foreground": "#747C90",
      "editorLineNumber.activeForeground": "#AAA2E8",
      "editor.selectionBackground": "#8B83D655",
      "editor.lineHighlightBackground": "#282D3D",
      "editorCursor.foreground": "#8B83D6",
      "editorWidget.background": "#222635",
      "editorWidget.border": "#303546",
      "editorSuggestWidget.background": "#222635",
      "scrollbarSlider.background": "#30354680",
    },
  });
  themeDefined = true;
}

// Extension → monaco language. nginx vhosts and systemd units get conf/ini;
// everything unknown is plaintext (monarch highlighting beats none).
function langFor(fileName: string | undefined, hint?: string): string {
  if (hint) return hint;
  const name = (fileName ?? "").toLowerCase();
  const ext = name.includes(".") ? name.slice(name.lastIndexOf(".")) : "";
  const map: Record<string, string> = {
    ".sh": "shell",
    ".bash": "shell",
    ".yaml": "yaml",
    ".yml": "yaml",
    ".json": "json",
    ".conf": "ini",
    ".cnf": "ini",
    ".ini": "ini",
    ".service": "ini",
    ".timer": "ini",
    ".py": "python",
    ".js": "javascript",
    ".mjs": "javascript",
    ".ts": "typescript",
    ".tsx": "typescript",
    ".md": "markdown",
    ".sql": "sql",
    ".rules": "shell",
    ".sources": "ini",
    ".cfg": "ini",
  };
  if (map[ext]) return map[ext];
  if (name.includes("nginx") || name.includes("vhost") || name.includes("sites-")) return "ini";
  if (name.endsWith("dockerfile")) return "dockerfile";
  return "plaintext";
}

export function CodeEditor(props: {
  value: string;
  fileName?: string;
  language?: string;
  onChange?: (v: string) => void;
  readOnly?: boolean;
  height?: string; // tailwind height class, default h-96
}) {
  const hostRef = useRef<HTMLDivElement>(null);
  const edRef = useRef<EditorInstance | null>(null);
  const [ready, setReady] = useState(false);
  const onChangeRef = useRef(props.onChange);
  onChangeRef.current = props.onChange;
  const lastEmitted = useRef<string>(props.value);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    let disposed = false;
    let ed: EditorInstance | null = null;
    (async () => {
      setupWorkers();
      const monaco = await import("monaco-editor");
      if (disposed || !hostRef.current) return;
      defineTheme(monaco);
      ed = monaco.editor.create(hostRef.current, {
        value: props.value,
        language: langFor(props.fileName, props.language),
        theme: "vesper-midnight",
        readOnly: !!props.readOnly,
        fontSize: 12.5,
        fontFamily: '"JetBrains Mono", ui-monospace, monospace',
        lineHeight: 1.55,
        minimap: { enabled: false },
        scrollBeyondLastLine: false,
        smoothScrolling: true,
        lineNumbers: "on",
        automaticLayout: true,
        renderLineHighlight: "line",
        padding: { top: 8, bottom: 8 },
        scrollbar: { verticalScrollbarSize: 8, horizontalScrollbarSize: 8 },
      });
      ed.onDidChangeModelContent(() => {
        const v = ed?.getValue() ?? "";
        lastEmitted.current = v;
        onChangeRef.current?.(v);
      });
      edRef.current = ed;
      setReady(true);
    })();
    return () => {
      disposed = true;
      ed?.dispose();
      edRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // external value changes (dialog reopened with a different file)
  useEffect(() => {
    const ed = edRef.current;
    if (ready && ed && props.value !== lastEmitted.current && ed.getValue() !== props.value) {
      ed.setValue(props.value);
      lastEmitted.current = props.value;
    }
  }, [props.value, ready]);

  // readOnly toggles without remount (view ↔ edit)
  useEffect(() => {
    edRef.current?.updateOptions({ readOnly: !!props.readOnly });
  }, [props.readOnly, ready]);

  return (
    <div className={`relative ${props.height ?? "h-96"} overflow-hidden rounded`}>
      {!ready && (
        <div className="absolute inset-0 bg-muted/30">
          <SkeletonBlock rows={8} />
        </div>
      )}
      <div ref={hostRef} className="h-full w-full" />
    </div>
  );
}