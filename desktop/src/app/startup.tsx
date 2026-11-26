"use client";

/**
 * Startup status — the renderer's single view of the backend lifecycle.
 *
 * Main starts the bundled backend, verifies the instance identity handshake and
 * pushes a status payload over the bridge (`lifecycle.onStatus`); this file
 * turns that into the workbench's readiness state. Two rules come straight from
 * the ticket:
 *
 *  - the workbench renders business data only when `phase === 'ready'` **and**
 *    the identity was verified — an unknown or foreign service on the port is
 *    never adopted;
 *  - a failed startup must never look like an empty workbench: the pages show
 *    the reason, the log folder and a retry, and no page pretends the list it
 *    cannot read is empty.
 *
 * Main keeps re-checking in the background while it is in the failed state
 * (bounded), so the retry action is a real re-check of a state machine that also
 * advances on its own — the button does not have to invent a second code path.
 */

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { Alert, Button, Space, Tooltip, Typography } from 'antd';
import { FolderOpenOutlined, ReloadOutlined } from '@ant-design/icons';

import type { StatusPayload } from '../types';

export interface StartupValue {
  /** Latest status payload from main, or null before the first read. */
  status: StatusPayload | null;
  /** True only when the backend is ready AND its identity was verified. */
  ready: boolean;
  /** True when startup failed (the reason is in `status.failure`). */
  failed: boolean;
  /** Human-readable phase label for the banner. */
  phaseLabel: string;
  /** Re-read the status (and, on the pages, re-run their boot). */
  retry: () => void;
  /** Counter incremented by `retry()`, so pages can key their boot on it. */
  retryKey: number;
  /** True while a retry/status read is in flight. */
  retrying: boolean;
  /** Last error from the status channel itself (never from the backend). */
  error: string | null;
  /** Ask main to open the log folder (the user-visible shortcut). */
  openLogs: () => void;
  /** Result of the last openLogs call, for the UI. */
  logsNotice: string | null;
}

const StartupContext = createContext<StartupValue | null>(null);

const PHASE_LABELS: Record<string, string> = {
  starting: '正在启动后端…',
  verifying: '正在校验后端身份…',
  ready: '后端已就绪',
  closing: '正在退出…',
  stopped: '已停止',
  failed: '后端未就绪',
};

export function StartupProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<StatusPayload | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [retryKey, setRetryKey] = useState(0);
  const [retrying, setRetrying] = useState(false);
  const [logsNotice, setLogsNotice] = useState<string | null>(null);

  useEffect(() => {
    const bridge = window.desktop;
    if (!bridge) {
      setError('桥接不可用：window.desktop 未注入。');
      return undefined;
    }
    const unsubscribe = bridge.lifecycle.onStatus((payload) => setStatus(payload));
    bridge.lifecycle
      .status()
      .then((result) => {
        if (result.ok) setStatus(result.data);
        else setError(`${result.error.code}: ${result.error.message}`);
      })
      .catch((caught: unknown) => setError(String(caught)));
    return unsubscribe;
  }, []);

  const retry = useCallback(() => {
    const bridge = window.desktop;
    setRetrying(true);
    setRetryKey((key) => key + 1);
    if (!bridge) {
      setRetrying(false);
      return;
    }
    bridge.lifecycle
      .status()
      .then((result) => {
        if (result.ok) {
          setStatus(result.data);
          setError(null);
        } else {
          setError(`${result.error.code}: ${result.error.message}`);
        }
      })
      .catch((caught: unknown) => setError(String(caught)))
      .finally(() => setRetrying(false));
  }, []);

  const openLogs = useCallback(() => {
    const bridge = window.desktop;
    if (!bridge) return;
    bridge.lifecycle
      .openLogs()
      .then((result) => {
        setLogsNotice(
          result.ok ? `已打开日志目录：${result.data.opened}` : `${result.error.code}: ${result.error.message}`,
        );
      })
      .catch((caught: unknown) => setLogsNotice(String(caught)));
  }, []);

  const value = useMemo<StartupValue>(() => {
    const phase = status?.phase ?? 'starting';
    return {
      status,
      ready: phase === 'ready' && status?.instanceVerified === true,
      failed: phase === 'failed',
      phaseLabel: PHASE_LABELS[phase] ?? phase,
      retry,
      retryKey,
      retrying,
      error,
      openLogs,
      logsNotice,
    };
  }, [status, retry, retryKey, retrying, error, openLogs, logsNotice]);

  return <StartupContext.Provider value={value}>{children}</StartupContext.Provider>;
}

export function useStartup(): StartupValue {
  const value = useContext(StartupContext);
  if (!value) throw new Error('useStartup must be used inside <StartupProvider>');
  return value;
}

/**
 * The startup banner: starting / verifying / ready / failed, with the failure
 * reason, the log folder and a retry action. Rendered in the shell so every
 * page is covered by the same surface.
 */
export function StartupBanner() {
  const { status, failed, ready, phaseLabel, retry, retrying, error, openLogs, logsNotice } =
    useStartup();

  if (error) {
    return (
      <Alert
        type="error"
        showIcon
        data-pc-testid="startup-banner"
        style={{ marginBottom: 16 }}
        message="无法读取启动状态"
        description={error}
      />
    );
  }

  if (failed) {
    const failure = status?.failure;
    const logPath = status?.logsDirPath ?? status?.logPath ?? '（未知）';
    return (
      <Alert
        type="error"
        showIcon
        data-pc-testid="startup-banner"
        style={{ marginBottom: 16 }}
        message={<span data-pc-testid="startup-failure">后端未就绪（<code data-pc-testid="startup-code">{failure?.code ?? 'UNKNOWN'}</code>）</span>}
        description={
          <Space direction="vertical" size={8} style={{ width: '100%' }}>
            <Typography.Text data-pc-testid="startup-reason">
              {failure?.message ?? '后端启动失败，原因未知。'}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              日志目录：<code data-pc-testid="startup-log-path">{logPath}</code>
              {logsNotice ? ` · ${logsNotice}` : ''}
            </Typography.Text>
            <Space wrap>
              <Button
                size="small"
                icon={<ReloadOutlined />}
                loading={retrying}
                data-pc-testid="startup-retry"
                onClick={retry}
              >
                重试
              </Button>
              <Button
                size="small"
                icon={<FolderOpenOutlined />}
                data-pc-testid="startup-open-logs"
                onClick={openLogs}
              >
                打开日志目录
              </Button>
              <Tooltip title="应用会按固定间隔自动重试；若另一个实例仍在运行，请先退出它。">
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  可先退出另一个实例再重试
                </Typography.Text>
              </Tooltip>
            </Space>
          </Space>
        }
      />
    );
  }

  if (status?.tray === 'failed') return (
    <Alert type="warning" showIcon data-pc-testid="tray-failure-warning"
      message="托盘不可用：窗口保持可见"
      description="关闭窗口会请求安全退出；生成期间会阻止退出，请等待完成或取消任务。" />
  );
  if (ready && status?.quitRefused) return (
    <Alert type="warning" showIcon data-pc-testid="quit-refused-warning" message={`上次退出未执行：${status.quitRefused.reason}`} />
  );
  if (ready) return null;

  return (
    <Alert
      type="info"
      showIcon
      data-pc-testid="startup-banner"
      style={{ marginBottom: 16 }}
      message={<span data-pc-testid="startup-phase">{phaseLabel}</span>}
      description="后端在本机 loopback 上启动并通过身份校验后，工作台才会显示数据。"
    />
  );
}
