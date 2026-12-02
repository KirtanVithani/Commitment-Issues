import * as vscode from 'vscode';
import * as path from 'path';

const SCHEME = 'ci-proposed';
const MAX_PREVIEW_ENTRIES = 50;
const previewContents = new Map<string, string>();
const didChangeEmitter = new vscode.EventEmitter<vscode.Uri>();

let providerRegistered = false;

export function registerMergeEditorProvider(context: vscode.ExtensionContext): void {
  if (providerRegistered) {
    return;
  }
  providerRegistered = true;

  const disposable = vscode.workspace.registerTextDocumentContentProvider(SCHEME, {
    onDidChange: didChangeEmitter.event,
    provideTextDocumentContent: (uri: vscode.Uri) => previewContents.get(uri.toString()) ?? '',
  });
  context.subscriptions.push(disposable, didChangeEmitter);
}

export async function showResolutionDiff(
  documentUri: vscode.Uri,
  proposedContent: string,
  score: number
): Promise<void> {
  const proposedUri = vscode.Uri.from({
    scheme: SCHEME,
    path: '/' + path.basename(documentUri.fsPath),
    query: `score=${score}&target=${encodeURIComponent(documentUri.fsPath)}`,
  });

  if (previewContents.size >= MAX_PREVIEW_ENTRIES) {
    const oldestKey = previewContents.keys().next().value;
    if (oldestKey !== undefined) {
      previewContents.delete(oldestKey);
    }
  }
  previewContents.set(proposedUri.toString(), proposedContent);
  didChangeEmitter.fire(proposedUri);

  await vscode.commands.executeCommand(
    'vscode.diff',
    documentUri,
    proposedUri,
    `CI Resolution (score: ${score}/100) — ${path.basename(documentUri.fsPath)}`
  );
}
