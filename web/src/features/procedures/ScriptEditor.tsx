// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  autocompletion,
  closeBrackets,
  closeBracketsKeymap,
  completionKeymap,
  type Completion,
  type CompletionContext,
} from "@codemirror/autocomplete";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { javascript } from "@codemirror/lang-javascript";
import {
  bracketMatching,
  defaultHighlightStyle,
  indentOnInput,
  syntaxHighlighting,
} from "@codemirror/language";
import { Compartment, EditorState } from "@codemirror/state";
import { oneDark } from "@codemirror/theme-one-dark";
import { EditorView, keymap, lineNumbers } from "@codemirror/view";
import { Paper, useComputedColorScheme } from "@mantine/core";
import { useEffect, useRef } from "react";

/** What a script can call (#84, ADR-0082); shown as completions. */
const apiCompletions: Completion[] = [
  {
    label: "get",
    type: "function",
    detail: "(path)",
    info: "GET an API path relative to /api/v1, e.g. environments/local/stacks; returns the JSON",
  },
  {
    label: "post",
    type: "function",
    detail: "(path, body)",
    info: "POST a JSON body; returns the JSON",
  },
  { label: "put", type: "function", detail: "(path, body)", info: "PUT a JSON body" },
  { label: "patch", type: "function", detail: "(path, body)", info: "PATCH a JSON body" },
  { label: "delete", type: "function", detail: "(path)", info: "DELETE" },
  {
    label: "wait",
    type: "function",
    detail: "(job)",
    info: "Wait until a job (an answer with a job, a job or its ID) ends; throws when it failed",
  },
  {
    label: "run",
    type: "function",
    detail: "(method, path, body)",
    info: "Start an operation and wait for its job",
  },
  { label: "sleep", type: "function", detail: "(ms)", info: "Pause" },
];

const globalCompletions: Completion[] = [
  { label: "nerdui", type: "namespace", info: "The API, as the user the procedure runs for" },
  { label: "log", type: "function", detail: "(...values)", info: "Write to the job's output" },
  { label: "console", type: "namespace" },
  { label: "procedure", type: "variable", info: "{ name }" },
];

function complete(ctx: CompletionContext) {
  const member = ctx.matchBefore(/nerdui\.\w*/);
  if (member) return { from: member.from + "nerdui.".length, options: apiCompletions };
  const word = ctx.matchBefore(/\w+/);
  if (!word || (word.from === word.to && !ctx.explicit)) return null;
  return { from: word.from, options: globalCompletions };
}

const baseTheme = EditorView.theme({
  "&": { fontSize: "var(--mantine-font-size-sm)", minHeight: "8rem", maxHeight: "50vh" },
  ".cm-scroller": { fontFamily: "var(--mantine-font-family-monospace)", overflow: "auto" },
});

const themeFor = (dark: boolean) =>
  dark ? oneDark : syntaxHighlighting(defaultHighlightStyle, { fallback: true });

/** A JavaScript editor with completions of the script API. Loaded lazily. */
export default function ScriptEditor({
  value,
  onChange,
  label,
}: {
  value: string;
  onChange: (v: string) => void;
  label: string;
}) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView>(null);
  const theme = useRef(new Compartment());
  const changed = useRef(onChange);
  useEffect(() => {
    changed.current = onChange;
  }, [onChange]);
  const dark = useComputedColorScheme("light") === "dark";

  useEffect(() => {
    if (!host.current) return;
    const v = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: value,
        extensions: [
          EditorView.contentAttributes.of({ "aria-label": label }),
          lineNumbers(),
          history(),
          indentOnInput(),
          bracketMatching(),
          closeBrackets(),
          javascript(),
          autocompletion({ override: [complete] }),
          keymap.of([
            ...closeBracketsKeymap,
            ...completionKeymap,
            ...historyKeymap,
            indentWithTab,
            ...defaultKeymap,
          ]),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) changed.current(u.state.doc.toString());
          }),
          baseTheme,
          theme.current.of(themeFor(dark)),
        ],
      }),
    });
    view.current = v;
    return () => {
      v.destroy();
      view.current = null;
    };
    // The editor keeps its own document; it is created once per step.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [label]);

  useEffect(() => {
    view.current?.dispatch({ effects: theme.current.reconfigure(themeFor(dark)) });
  }, [dark]);

  return (
    <Paper withBorder>
      <div ref={host} />
    </Paper>
  );
}
