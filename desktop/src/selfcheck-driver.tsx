"use client";

/**
 * Acceptance-harness driver (experiment runs only).
 *
 * When the app is started by `scripts/selfcheck.mjs` (`--rl-experiment=1`) the
 * preload exposes `window.__probe`, and this component runs the fixed check set
 * for the run kind main selected:
 *
 *  - `workbench` / `restart` → `runSelfCheck` (the full page + bridge +
 *    download + lifecycle set);
 *  - `startup-failure`       → `runStartupSelfCheck` (the failure surface).
 *
 * It renders nothing: the checks drive the real workbench DOM. The report goes
 * back to main, which appends its own checks, verifies the whole id set against
 * the run kind's manifest and exits with the run's status.
 */

import { useEffect, useRef } from 'react';

import { runOwnerScenario } from './selfcheck-owner';
import { runSelfCheck } from './selfcheck';
import { runIssue40SelfCheck } from './selfcheck-issue40';
import { runIssue43SelfCheck } from './selfcheck-issue43';
import { runIssue46SelfCheck } from './selfcheck-issue46';
import { runStartupSelfCheck, runVersionMismatchSelfCheck } from './selfcheck-startup';

export function SelfCheckDriver() {
  const started = useRef(false);

  useEffect(() => {
    const probe = window.__probe;
    if (started.current || !probe) return;
    started.current = true;

    if (probe.kind.startsWith('owner-crash') || probe.kind === 'owner-recovery' || probe.kind === 'owner-tray') {
      void runOwnerScenario(probe.kind).catch(error => console.error('OWNER_SCENARIO_FAILED', String(error)));
      return;
    }

    const log = (line: string) => {
      // The window is the product now (there is no console panel): the check
      // log goes to the renderer console, the durable copy is the report.
      console.log(`[selfcheck] ${line}`);
    };
    const send = async (payload: {
      startedAt: string;
      checks: unknown[];
      saveResults?: unknown[];
      quitRefusals?: unknown[];
      uiConfig?: unknown;
      policyState?: unknown;
    }) => {
      const sent = await probe.report({
        startedAt: payload.startedAt,
        checks: payload.checks,
        saveResults: payload.saveResults ?? [],
        quitRefusals: payload.quitRefusals ?? [],
        uiConfig: payload.uiConfig ?? null,
        policyState: payload.policyState ?? null,
      });
      console.log(`[selfcheck] report: ${JSON.stringify(sent)}`);
      return sent;
    };

    const run =
      probe.kind === 'startup-failure' || probe.kind === 'startup-version-mismatch'
        ? async () => {
            const report = probe.kind === 'startup-version-mismatch'
              ? await runVersionMismatchSelfCheck(log)
              : await runStartupSelfCheck(log);
            return { ...report, saveResults: [], quitRefusals: [], uiConfig: null };
          }
        : probe.kind === 'issue40'
          ? async () => runIssue40SelfCheck(log)
          : probe.kind === 'issue43'
            ? async () => runIssue43SelfCheck(log)
            : probe.kind === 'issue46'
              ? async () => runIssue46SelfCheck(log)
              : async () => {
              const report = await runSelfCheck(log);
              return { ...report, quitRefusals: report.quitRefusals };
            };

    void run()
      .then(send)
      .catch(async (error: unknown) => {
        const message = String((error as Error)?.message ?? error).slice(0, 200);
        log(`self-check aborted: ${message}`);
        await send({
          startedAt: new Date().toISOString(),
          checks: [
            { id: 'self-check-aborted', surface: 'renderer', status: 'fail', detail: message },
          ],
        });
      });
  }, []);

  return null;
}
