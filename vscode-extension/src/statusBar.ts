import * as vscode from 'vscode';

export class CIStatusBarItem {
  private item: vscode.StatusBarItem;

  constructor() {
    this.item = vscode.window.createStatusBarItem(
      vscode.StatusBarAlignment.Left,
      100
    );
    this.item.command = 'commitmentIssues.resolveConflict';
  }

  showIdle(): void {
    this.item.text = '$(git-merge) CI';
    this.item.tooltip = 'Commitment Issues: ready';
    this.item.backgroundColor = undefined;
    this.item.show();
  }

  showConflictDetected(fileName: string): void {
    this.item.text = '$(warning) CI: Conflict detected';
    this.item.tooltip = `Commitment Issues: conflict found in ${fileName}\nClick to resolve`;
    this.item.backgroundColor = new vscode.ThemeColor('statusBarItem.warningBackground');
    this.item.show();
  }

  update(score: number): void {
    const icon = score >= 80 ? '$(check)' : score >= 60 ? '$(warning)' : '$(error)';
    const color =
      score >= 80
        ? undefined
        : score >= 60
        ? new vscode.ThemeColor('statusBarItem.warningBackground')
        : new vscode.ThemeColor('statusBarItem.errorBackground');

    this.item.text = `${icon} CI: Score ${score}`;
    this.item.tooltip = `Commitment Issues: last resolution score ${score}/100`;
    this.item.backgroundColor = color;
    this.item.show();
  }

  dispose(): void {
    this.item.dispose();
  }
}
