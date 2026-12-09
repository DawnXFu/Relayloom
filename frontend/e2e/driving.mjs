/**
 * Browser-driving primitives shared by the E2E suite and the screenshot capture.
 *
 * Both scripts drive the same UI over the DevTools protocol, so the interaction
 * rules live here exactly once. Each one is a workaround for a real Ant Design
 * or CDP behaviour, and getting it wrong in a copy silently breaks the other
 * caller:
 *
 * - A press without a `buttons` bitmask never opens a Select.
 * - Ant Design mounts every Select's option list inside one shared popup, so a
 *   plain DOM match can resolve to a list that is not the visible one. Elements
 *   therefore only count once they are hit-testable at their own centre.
 * - Coordinates read while a dialog or popup is still animating are stale, so a
 *   press lands on the mask and the failure surfaces far away, as a timeout on
 *   whatever the caller expected next. `click` waits for a stable position.
 */
import { eventually } from './browser.mjs';

/** Resolves the first matching, visible and hit-testable element into a rect. */
function locate(selector, text, root, rootText, scroll) {
  const visible = (element) => element.getClientRects().length && getComputedStyle(element).visibility === 'visible';
  const scopes = [...document.querySelectorAll(root)].filter((item) => !rootText || item.innerText.includes(rootText));
  const element = scopes.flatMap((scope) => [...scope.querySelectorAll(selector)]).find((item) => visible(item) &&
    (!scroll || !item.matches(':disabled,[aria-disabled="true"]')) && (
    !text || item.textContent.trim() === text || item.getAttribute('aria-label') === text || item.title === text
  ));
  if (!element) return null;
  if (scroll) element.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  const { x, y, width, height } = element.getBoundingClientRect();
  if (scroll && !element.contains(document.elementFromPoint(x + width / 2, y + height / 2))) return null;
  return { x, y, width, height };
}

const ACTIVE_DROPDOWN = '.ant-select-dropdown:not(.ant-select-dropdown-hidden)';

export function createDriver(browser) {
  const element = (selector, text = '', root = 'body', rootText = '', scroll = false) =>
    browser.evaluate(locate, selector, text, root, rootText, scroll);

  const contains = (text, selector = 'main') => browser.evaluate((value, query) =>
    [...document.querySelectorAll(query)].some((node) => node.getClientRects().length && node.innerText.includes(value)),
  text, selector);

  const waitText = (text, selector) => eventually(() => contains(text, selector), `visible "${text}" in ${selector ?? 'main'}`);

  const waitGone = (text, selector) => eventually(async () => !await contains(text, selector), `"${text}" disappears`);

  /** Polls `check` without throwing, so a caller can retry instead of failing outright. */
  const settles = async (check, timeout = 1500) => {
    const deadline = performance.now() + timeout;
    do {
      if (await check()) return true;
      await new Promise((resolve) => setTimeout(resolve, 50));
    } while (performance.now() < deadline);
    return false;
  };

  const click = async (selector, text = '', root = 'body', rootText = '') => {
    let previous;
    const rect = await eventually(async () => {
      const position = await element(selector, text, root, rootText, true);
      const stable = position && previous && Math.abs(position.x - previous.x) < 1 && Math.abs(position.y - previous.y) < 1;
      previous = position;
      return stable && position;
    }, `click ${selector} "${text}" in ${root} "${rootText}"`);
    const x = rect.x + rect.width / 2;
    const y = rect.y + rect.height / 2;
    await browser.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y });
    await browser.send('Input.dispatchMouseEvent', { type: 'mousePressed', x, y, button: 'left', buttons: 1, clickCount: 1 });
    await browser.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x, y, button: 'left', buttons: 0, clickCount: 1 });
  };

  const nav = async (title) => {
    await click('.nav-link', title);
    await eventually(() => element('.nav-link[aria-current="page"]', title), `active navigation "${title}"`);
  };

  /**
   * Picks a dropdown option. Whether the popup then unmounts depends on the
   * Select, so closing it is a best-effort wait rather than an assertion: the
   * caller is expected to wait for the effect it actually cares about.
   */
  const choose = async (label) => {
    await click('.ant-select-item-option-content', label, ACTIVE_DROPDOWN);
    await settles(async () => !await element(ACTIVE_DROPDOWN), 1200);
  };

  const viewport = (width, height, scale = 1) => browser.send('Emulation.setDeviceMetricsOverride', {
    width, height, deviceScaleFactor: scale, mobile: false,
  });

  return { element, contains, waitText, waitGone, settles, click, nav, choose, viewport };
}
