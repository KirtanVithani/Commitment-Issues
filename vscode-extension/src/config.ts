import * as vscode from 'vscode';

export interface CIConfig {
  binaryPath: string;
  provider: 'ollama' | 'gemini' | 'groq';
  model: string;
  minVerificationScore: number;
  autoApplyAboveThreshold: boolean;
  serverPort: number;
  autoDetectConflicts: boolean;
}

export function getConfig(): CIConfig {
  const cfg = vscode.workspace.getConfiguration('commitmentIssues');
  return {
    binaryPath: cfg.get<string>('binaryPath', ''),
    provider: cfg.get<'ollama' | 'gemini' | 'groq'>('provider', 'ollama'),
    model: cfg.get<string>('model', ''),
    minVerificationScore: cfg.get<number>('minVerificationScore', 80),
    autoApplyAboveThreshold: cfg.get<boolean>('autoApplyAboveThreshold', false),
    serverPort: cfg.get<number>('serverPort', 8081),
    autoDetectConflicts: cfg.get<boolean>('autoDetectConflicts', true),
  };
}

export function getThreshold(): number {
  return getConfig().minVerificationScore;
}
