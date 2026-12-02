import * as vscode from 'vscode';
import { CIServer } from './server';
import { ConflictProvider } from './conflictProvider';
import { CIStatusBarItem } from './statusBar';
import { showResolutionDiff, registerMergeEditorProvider } from './mergeEditor';
import { getConfig, getThreshold } from './config';

let server: CIServer | null = null;
let provider: ConflictProvider | null = null;
let statusBar: CIStatusBarItem | null = null;

export async function activate(context: vscode.ExtensionContext): Promise<void> {
  registerMergeEditorProvider(context);
  server = new CIServer(context);
  provider = new ConflictProvider(server);
  statusBar = new CIStatusBarItem();

  statusBar.showIdle();

  // Register: Resolve Conflict in Current File
  context.subscriptions.push(
    vscode.commands.registerCommand('commitmentIssues.resolveConflict', async () => {
      const editor = vscode.window.activeTextEditor;
      if (!editor) {
        vscode.window.showInformationMessage('No file open.');
        return;
      }

      const doc = editor.document;
      if (!ConflictProvider.hasConflictMarkers(doc)) {
        vscode.window.showInformationMessage('No conflict markers found in this file.');
        return;
      }

      await vscode.window.withProgress(
        {
          location: vscode.ProgressLocation.Notification,
          title: 'CI: Resolving conflict...',
          cancellable: false,
        },
        async () => {
          if (!provider || !statusBar || !server) return;

          const result = await provider.resolveFile(doc.uri.fsPath);
          if (!result) return;

          statusBar.update(result.score);
          const threshold = getThreshold();
          const ciServer = server;

          const applyResolved = async (): Promise<boolean> => {
            const applied = await ciServer.approveAndApply(result);
            if (applied) {
              vscode.window.showInformationMessage(
                `✓ Conflict resolved (verification score: ${result.score}/100)`
              );
              // The resolution was written to disk. Focus the target document
              // (so an open ci-proposed diff tab is not targeted) and reload
              // from disk, warning first if the buffer has unsaved edits.
              const promptMsg = doc.isDirty
                ? 'CI: Resolution written to disk, but the editor has unsaved edits. Discard local edits and reload from disk?'
                : 'CI: Resolution written to disk. Reload the editor to see the merged file?';
              const actionLabel = doc.isDirty ? 'Discard & Reload' : 'Reload File';
              const reload = await vscode.window.showInformationMessage(
                promptMsg,
                actionLabel,
                'Dismiss'
              );
              if (reload === actionLabel) {
                await vscode.window.showTextDocument(doc, { preview: false });
                await vscode.commands.executeCommand('workbench.action.files.revert');
              }
            }
            return applied;
          };

          if (result.score >= threshold) {
            await applyResolved();
          } else {
            // Show diff for manual review
            await showResolutionDiff(doc.uri, result.proposedContent, result.score);
            const action = await vscode.window.showWarningMessage(
              `CI: Resolution score ${result.score}/100 (below threshold ${threshold}). Review the diff and apply manually if satisfied.`,
              'Apply Anyway',
              'Dismiss'
            );
            if (action === 'Apply Anyway') {
              await applyResolved();
            }
          }
        }
      );
    })
  );

  // Register: Preview Merge Risk
  context.subscriptions.push(
    vscode.commands.registerCommand('commitmentIssues.previewMergeRisk', async () => {
      const ours = await vscode.window.showInputBox({
        prompt: 'Your branch or ref (ours)',
        placeHolder: 'e.g. feat/my-feature',
      });
      if (!ours) return;

      const theirs = await vscode.window.showInputBox({
        prompt: 'Target branch or ref (theirs)',
        placeHolder: 'e.g. main',
        value: 'main',
      });
      if (!theirs) return;

      vscode.window.showInformationMessage(
        `CI: Merge risk analysis for ${ours} → ${theirs} is available via: ci report --ours ${ours} --theirs ${theirs}`
      );
    })
  );

  // Register: Restart Server
  context.subscriptions.push(
    vscode.commands.registerCommand('commitmentIssues.restartServer', async () => {
      if (server) {
        await server.restart();
        statusBar?.showIdle();
        vscode.window.showInformationMessage('CI server restarted.');
      }
    })
  );

  // Auto-detect conflicts in opened documents
  if (getConfig().autoDetectConflicts) {
    context.subscriptions.push(
      vscode.workspace.onDidOpenTextDocument((doc) => {
        if (doc.uri.scheme === 'file' && ConflictProvider.hasConflictMarkers(doc)) {
          statusBar?.showConflictDetected(doc.uri.fsPath);
          vscode.window.showInformationMessage(
            `CI: Conflict detected in ${doc.fileName.split(/[\\/]/).pop()}`,
            'Resolve with CI'
          ).then(action => {
            if (action === 'Resolve with CI') {
              vscode.commands.executeCommand('commitmentIssues.resolveConflict');
            }
          });
        }
      })
    );

    // Check already open documents
    vscode.workspace.textDocuments.forEach(doc => {
      if (doc.uri.scheme === 'file' && ConflictProvider.hasConflictMarkers(doc)) {
        statusBar?.showConflictDetected(doc.uri.fsPath);
      }
    });
  }

  // Start the CI server
  await server.start();

  context.subscriptions.push({
    dispose: () => {
      server?.dispose();
      statusBar?.dispose();
    },
  });
}

export function deactivate(): void {
  server?.dispose();
}
