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
              statusBar?.showIdle();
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

          if (getConfig().autoApplyAboveThreshold && result.score >= threshold) {
            await applyResolved();
          } else {
            // Show diff and require explicit user confirmation before writing to disk.
            await showResolutionDiff(doc.uri, result.proposedContent, result.score);
            const prompt =
              result.score >= threshold
                ? `CI: Resolution verified (${result.score}/100). Review the diff and apply to ${doc.fileName.split(/[\\/]/).pop()}?`
                : `CI: Resolution score ${result.score}/100 (below threshold ${threshold}). Review the diff and apply manually if satisfied.`;
            const actionLabel = result.score >= threshold ? 'Apply Resolution' : 'Apply Anyway';
            const action =
              result.score >= threshold
                ? await vscode.window.showInformationMessage(prompt, actionLabel, 'Dismiss')
                : await vscode.window.showWarningMessage(prompt, actionLabel, 'Dismiss');
            if (action === actionLabel) {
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

      const ciServer = server;
      const summary = await vscode.window.withProgress(
        {
          location: vscode.ProgressLocation.Notification,
          title: `CI: Comparing ${ours} → ${theirs}...`,
          cancellable: false,
        },
        async () => (ciServer ? ciServer.compareRefs(ours, theirs) : null)
      );
      if (!summary) return;

      const blocking =
        summary.structuralCollisions +
        summary.contentConflicts +
        summary.addAddConflicts +
        summary.deleteModifyConflicts +
        summary.renameConflicts +
        summary.binaryConflicts;
      const risk = blocking === 0 ? 'Low' : blocking <= 3 ? 'Moderate' : 'High';
      const detail = [
        `${blocking} conflicting file(s) out of ${summary.totalFiles} changed.`,
        `Structural collisions: ${summary.structuralCollisions}`,
        `Content conflicts: ${summary.contentConflicts}`,
        `Add/add: ${summary.addAddConflicts} · delete/modify: ${summary.deleteModifyConflicts} · rename: ${summary.renameConflicts} · binary: ${summary.binaryConflicts}`,
        `One-sided edits — ours: ${summary.oursOnly} · theirs: ${summary.theirsOnly}`,
        summary.errors > 0 ? `Analysis errors: ${summary.errors}` : '',
      ]
        .filter(Boolean)
        .join('\n');

      const action = await vscode.window.showInformationMessage(
        `CI: ${risk} merge risk for ${ours} → ${theirs}`,
        { modal: true, detail },
        'Open Analysis UI'
      );
      if (action === 'Open Analysis UI' && ciServer) {
        await vscode.env.openExternal(vscode.Uri.parse(ciServer.getBaseURL()));
      }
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
