import * as cp from 'child_process';
import * as fs from 'fs';
import * as net from 'net';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';
import { getConfig } from './config';

// Comparable form of a filesystem path: absolute, forward slashes, and
// lower-cased on Windows where paths are case-insensitive.
function normalizePath(p: string): string {
  const abs = path.resolve(p);
  const posix = abs.replace(/\\/g, '/').replace(/\/+$/, '');
  return process.platform === 'win32' ? posix.toLowerCase() : posix;
}

// isPortOpen reports whether something is already listening on a TCP port.
function isPortOpen(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const socket = net.connect({ host: '127.0.0.1', port });
    const done = (open: boolean) => {
      socket.removeAllListeners();
      socket.destroy();
      resolve(open);
    };
    socket.setTimeout(750);
    socket.once('connect', () => done(true));
    socket.once('timeout', () => done(false));
    socket.once('error', () => done(false));
  });
}

export interface MergeRiskSummary {
  totalFiles: number;
  structuralCollisions: number;
  contentConflicts: number;
  addAddConflicts: number;
  deleteModifyConflicts: number;
  renameConflicts: number;
  binaryConflicts: number;
  errors: number;
  oursOnly: number;
  theirsOnly: number;
}

export interface ResolutionResult {
  resolutionId: string;
  repositoryRoot: string;
  file: string;
  revision: number;
  // The complete proposed file content after splicing every collision in the
  // conflict region. Read-only; never written to disk by the extension.
  proposedContent: string;
  // Read-only unified diff of proposedContent vs the current file.
  diff: string;
  score: number;
  // Every resolution sharing the conflict region; all must be approved before apply.
  regionResolutionIds?: string[];
}

interface ParsedApiError {
  code?: string;
  message?: string;
}

async function parseApiError(resp: Response): Promise<ParsedApiError> {
  const body = (await resp.json().catch(() => ({}))) as {
    code?: string;
    message?: string;
    error?: { code?: string; message?: string };
  };
  return {
    code: body?.error?.code ?? body?.code,
    message: body?.error?.message ?? body?.message,
  };
}

function toPosixPath(p: string): string {
  return p.replace(/\\/g, '/');
}

function isExistingFile(filePath: string): boolean {
  try {
    return fs.statSync(filePath).isFile();
  } catch {
    return false;
  }
}

export class CIServer {
  private process: cp.ChildProcess | null = null;
  private ready = false;
  private lastExitCode: number | null = null;
  private port: number;
  private outputChannel: vscode.OutputChannel;

  constructor(private context: vscode.ExtensionContext) {
    this.port = getConfig().serverPort;
    this.outputChannel = vscode.window.createOutputChannel('Commitment Issues');
    context.subscriptions.push(this.outputChannel);
  }

  async start(): Promise<void> {
    const binaryPath = this.findBinary();
    if (!binaryPath) {
      this.outputChannel.appendLine('⚠ commitment-issues binary not found in PATH or settings.');
      this.outputChannel.appendLine('  Install: curl -fsSL https://raw.githubusercontent.com/devlup-labs/Commitment-Issues/main/install.sh | bash');
      vscode.window.showWarningMessage(
        'Commitment Issues: binary not found. Install from GitHub or set commitmentIssues.binaryPath.',
        'Open Settings'
      ).then(action => {
        if (action === 'Open Settings') {
          vscode.commands.executeCommand('workbench.action.openSettings', 'commitmentIssues.binaryPath');
        }
      });
      return;
    }

    const workspaceRoot = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath ?? '.';
    const cfg = getConfig();
    this.port = cfg.serverPort;
    this.lastExitCode = null;

    this.outputChannel.appendLine(`→ Starting CI server on 127.0.0.1:${this.port}...`);
    this.outputChannel.appendLine(`  Binary: ${binaryPath}`);
    this.outputChannel.appendLine(`  Workspace: ${workspaceRoot}`);
    this.outputChannel.appendLine(`  Provider: ${cfg.provider}`);

    // Another window (or a standalone `ci serve`) may already own the port.
    // Reuse it only when it serves this workspace; never adopt a server that
    // is analyzing a different repository, and never spawn a doomed process.
    if (await this.attachToExisting(workspaceRoot)) {
      return;
    }

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      AI_PROVIDER: cfg.provider,
    };
    if (cfg.model) {
      env['AI_MODEL'] = cfg.model;
    } else {
      delete env['AI_MODEL'];
    }

    this.process = cp.spawn(
      binaryPath,
      ['serve', '--port', `127.0.0.1:${this.port}`, workspaceRoot],
      { env, cwd: workspaceRoot, stdio: ['ignore', 'pipe', 'pipe'] }
    );
    this.process.on('error', (err) => {
      this.ready = false;
      this.lastExitCode = -1;
      this.outputChannel.appendLine(`✗ Failed to start CI server: ${err.message}`);
    });

    this.process.stdout?.on('data', (data: Buffer) => {
      this.outputChannel.append(data.toString());
    });
    this.process.stderr?.on('data', (data: Buffer) => {
      this.outputChannel.append(data.toString());
    });
    this.process.on('exit', (code) => {
      this.ready = false;
      this.lastExitCode = code ?? -1;
      this.outputChannel.appendLine(`CI server exited with code ${code}`);
    });

    // Poll for readiness (up to 10 seconds), aborting early if process exits.
    await this.waitForReady(10000);
  }

  // attachToExisting returns true when the caller must not start a new server:
  // either an existing server for this workspace was adopted (ready), or the
  // port is held by something else and the user has been told to pick a port.
  private async attachToExisting(workspaceRoot: string): Promise<boolean> {
    const base = `http://127.0.0.1:${this.port}`;
    let existingRepo: string | undefined;

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 1500);
    try {
      const resp = await fetch(`${base}/api/repository`, { signal: controller.signal });
      if (resp.ok) {
        const body = await resp.json() as { data?: { path?: string } };
        existingRepo = body?.data?.path;
      }
    } catch {
      // Nothing answering HTTP on that port.
    } finally {
      clearTimeout(timer);
    }

    if (existingRepo !== undefined) {
      if (existingRepo && normalizePath(existingRepo) === normalizePath(workspaceRoot)) {
        this.ready = true;
        this.outputChannel.appendLine(
          `✓ Reusing the CI server already running on 127.0.0.1:${this.port} (same workspace)`
        );
        return true;
      }
      this.outputChannel.appendLine(
        `✗ Port ${this.port} already serves a different workspace: ${existingRepo ?? 'unknown'}`
      );
      void vscode.window.showErrorMessage(
        `Commitment Issues: port ${this.port} is already used by a CI server for another workspace` +
        `${existingRepo ? ` (${existingRepo})` : ''}. Set "commitmentIssues.serverPort" to a free port for this window.`
      );
      return true;
    }

    if (await isPortOpen(this.port)) {
      this.outputChannel.appendLine(`✗ Port ${this.port} is in use by another process.`);
      void vscode.window.showErrorMessage(
        `Commitment Issues: port ${this.port} is in use by another process. Set "commitmentIssues.serverPort" to a free port.`
      );
      return true;
    }

    return false;
  }

  // compareRefs asks the server for a 3-way comparison of two refs. The server
  // performs all git and AST work; the extension only renders the summary.
  async compareRefs(ours: string, theirs: string): Promise<MergeRiskSummary | null> {
    if (!this.ready) {
      vscode.window.showWarningMessage('Commitment Issues server is not ready yet. Please wait.');
      return null;
    }
    const workspaceRoot = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath ?? '.';
    try {
      const resp = await fetch(`http://127.0.0.1:${this.port}/api/compare`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          repositoryRoot: workspaceRoot,
          oursRef: ours,
          theirsRef: theirs,
          activate: false,
        }),
      });
      if (!resp.ok) {
        const err = await parseApiError(resp);
        throw new Error(err.message ?? `Server returned ${resp.status}`);
      }
      const payload = await resp.json() as { data?: { summary?: MergeRiskSummary } };
      return payload.data?.summary ?? null;
    } catch (err) {
      vscode.window.showErrorMessage(
        `CI merge risk error: ${err instanceof Error ? err.message : String(err)}`
      );
      return null;
    }
  }

  private async waitForReady(timeoutMs: number): Promise<void> {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (this.lastExitCode !== null) {
        this.outputChannel.appendLine(`✗ CI server exited early with code ${this.lastExitCode}`);
        return;
      }
      try {
        const response = await fetch(`http://127.0.0.1:${this.port}/api/repository`);
        if (response.ok || response.status === 400) {
          this.ready = true;
          this.outputChannel.appendLine(`✓ CI server ready on 127.0.0.1:${this.port}`);
          return;
        }
      } catch {
        // Not ready yet
      }
      await new Promise(resolve => setTimeout(resolve, 300));
    }
    this.outputChannel.appendLine('⚠ CI server did not become ready in time');
    void vscode.window.showWarningMessage(
      'Commitment Issues: the analysis server did not become ready. See the "Commitment Issues" output channel for details.'
    );
  }

  async resolveFile(filePath: string): Promise<ResolutionResult | null> {
    if (!this.ready) {
      vscode.window.showWarningMessage('Commitment Issues server is not ready yet. Please wait.');
      return null;
    }

    try {
      const workspaceRoot = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
      const relPath = workspaceRoot
        ? toPosixPath(path.relative(workspaceRoot, filePath))
        : toPosixPath(filePath);
      const normFull = toPosixPath(filePath);

      const response = await fetch(
        `http://127.0.0.1:${this.port}/api/suggestions?file=${encodeURIComponent(relPath)}`
      );
      if (!response.ok) {
        const err = await parseApiError(response);
        throw new Error(err.message ?? `Server returned ${response.status}`);
      }
      const data = await response.json() as {
        success: boolean;
        data: Array<{
          file: string;
          resolutionId?: string;
          resolution?: {
            suggested_code?: string;
          };
          verification?: { score: number };
          explanation?: string;
        }>;
      };

      const suggestion = data.data?.find(s => {
        const sf = toPosixPath(s.file);
        return sf === relPath || sf === normFull || normFull.endsWith('/' + sf);
      });

      if (!suggestion || !suggestion.resolutionId) {
        vscode.window.showInformationMessage('No AI resolution available for this file. Try running "ci resolve" first.');
        return null;
      }

      return this.previewResolution(suggestion.resolutionId, suggestion.file, filePath, suggestion.verification?.score ?? 0);
    } catch (err) {
      vscode.window.showErrorMessage(`CI resolution error: ${err instanceof Error ? err.message : String(err)}`);
      return null;
    }
  }

  async previewResolution(
    resolutionId: string,
    file: string,
    localFilePath: string,
    score: number
  ): Promise<ResolutionResult | null> {
    try {
      const getRes = await fetch(`http://127.0.0.1:${this.port}/api/resolutions/${encodeURIComponent(resolutionId)}`);
      if (!getRes.ok) {
        const err = await parseApiError(getRes);
        throw new Error(`Could not load resolution: ${err.message ?? getRes.status}`);
      }
      const getData = await getRes.json() as {
        success: boolean;
        data: { repository: string; file: string; revision: number };
      };
      const res = getData.data;
      if (!res) {
        throw new Error('Resolution record missing repository/file');
      }

      const preview = await fetch(`http://127.0.0.1:${this.port}/api/resolutions/${encodeURIComponent(resolutionId)}/preview`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          resolutionId,
          repositoryRoot: res.repository,
          file: res.file,
          suggestionRevision: res.revision,
        }),
      });
      if (!preview.ok) {
        const err = await parseApiError(preview);
        throw new Error(`Preview failed: ${err.message ?? preview.status}`);
      }
      const previewData = await preview.json() as {
        success: boolean;
        data: { repository: string; file: string };
        proposedContent?: string;
        unifiedDiff?: string;
        regionResolutionIds?: string[];
      };

      return {
        resolutionId,
        repositoryRoot: res.repository,
        file: res.file,
        revision: res.revision,
        proposedContent: previewData.proposedContent ?? '',
        diff: previewData.unifiedDiff ?? '',
        score,
        regionResolutionIds: previewData.regionResolutionIds,
      };
    } catch (err) {
      vscode.window.showErrorMessage(`CI resolution error: ${err instanceof Error ? err.message : String(err)}`);
      return null;
    }
  }

  // Approve then apply a resolution through the server. The server applies the
  // combined replacement for the entire conflict region (every sibling
  // collision), so no collision is silently deleted.
  async approveAndApply(result: ResolutionResult): Promise<boolean> {
    try {
      const idsToApprove = result.regionResolutionIds && result.regionResolutionIds.length > 0
        ? Array.from(new Set([result.resolutionId, ...result.regionResolutionIds]))
        : [result.resolutionId];

      for (const id of idsToApprove) {
        const approve = await fetch(`http://127.0.0.1:${this.port}/api/resolutions/${encodeURIComponent(id)}/approve`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            resolutionId: id,
            repositoryRoot: result.repositoryRoot,
            file: result.file,
            suggestionRevision: result.revision,
          }),
        });
        if (!approve.ok) {
          const err = await parseApiError(approve);
          if (err.code === 'ALREADY_APPLIED') {
            if (id === result.resolutionId) {
              vscode.window.showInformationMessage('CI: This conflict was already applied.');
              return true;
            }
            continue;
          }
          throw new Error(`Approve failed: ${err.message ?? approve.status}`);
        }
      }

      const apply = await fetch(`http://127.0.0.1:${this.port}/api/resolutions/${encodeURIComponent(result.resolutionId)}/apply`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          resolutionId: result.resolutionId,
          repositoryRoot: result.repositoryRoot,
          file: result.file,
          suggestionRevision: result.revision,
        }),
      });
      if (!apply.ok) {
        const err = await parseApiError(apply);
        if (err.code === 'ALREADY_APPLIED') {
          vscode.window.showInformationMessage('CI: This conflict was already applied.');
          return true;
        }
        throw new Error(`Apply failed: ${err.message ?? apply.status}`);
      }

      return true;
    } catch (err) {
      vscode.window.showErrorMessage(`CI apply error: ${err instanceof Error ? err.message : String(err)}`);
      return false;
    }
  }

  async restart(): Promise<void> {
    await this.stopProcess();
    this.ready = false;
    await this.start();
  }

  private async stopProcess(): Promise<void> {
    const proc = this.process;
    this.process = null;
    this.ready = false;
    if (!proc || proc.exitCode !== null || proc.killed) {
      return;
    }
    await new Promise<void>((resolve) => {
      let settled = false;
      const done = () => {
        if (!settled) {
          settled = true;
          resolve();
        }
      };
      proc.once('exit', done);
      proc.kill();
      setTimeout(() => {
        if (!settled) {
          try {
            proc.kill('SIGKILL');
          } catch {
            // already exited
          }
          done();
        }
      }, 3000);
    });
  }

  findBinary(): string | null {
    const configured = getConfig().binaryPath;
    if (configured) {
      if (!vscode.workspace.isTrusted) {
        this.outputChannel.appendLine('⚠ Ignoring workspace commitmentIssues.binaryPath in untrusted workspace.');
      } else if (isExistingFile(configured)) {
        return configured;
      }
    }
    const localBinCandidates = [
      path.join(os.homedir(), '.local', 'bin', process.platform === 'win32' ? 'ci.exe' : 'ci'),
      path.join(os.homedir(), '.local', 'bin', process.platform === 'win32' ? 'commitment-issues.exe' : 'commitment-issues'),
    ];
    for (const name of ['ci', 'commitment-issues']) {
      try {
        const cmd = process.platform === 'win32' ? 'where.exe' : 'which';
        const result = cp.execFileSync(
          cmd,
          [name],
          { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }
        ).trim().split('\n')[0].trim();
        if (result && isExistingFile(result)) {
          return result;
        }
      } catch {
        // not found in PATH
      }
    }
    for (const candidate of localBinCandidates) {
      if (isExistingFile(candidate)) {
        return candidate;
      }
    }
    return null;
  }

  getBaseURL(): string {
    return `http://127.0.0.1:${this.port}`;
  }

  dispose(): void {
    if (this.process) {
      this.process.kill();
      this.process = null;
    }
    this.ready = false;
  }
}
