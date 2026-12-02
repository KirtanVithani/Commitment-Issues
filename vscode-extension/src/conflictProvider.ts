import * as vscode from 'vscode';
import { CIServer, ResolutionResult } from './server';

export type ConflictResolution = ResolutionResult;

export class ConflictProvider {
  constructor(private server: CIServer) {}

  async resolveFile(filePath: string): Promise<ConflictResolution | null> {
    return this.server.resolveFile(filePath);
  }

  static hasConflictMarkers(document: vscode.TextDocument): boolean {
    const text = document.getText();
    return text.includes('<<<<<<<') && text.includes('=======') && text.includes('>>>>>>>');
  }

  static getConflictFiles(documents: readonly vscode.TextDocument[]): vscode.TextDocument[] {
    return documents.filter(doc =>
      doc.uri.scheme === 'file' && this.hasConflictMarkers(doc)
    );
  }
}
