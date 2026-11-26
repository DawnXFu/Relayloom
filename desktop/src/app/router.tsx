/** Local navigation for the five workbench pages. Components stay mounted and
 * hidden on route changes so source and policy drafts survive navigation.
 * No location/history navigation or frontend HTTP service is involved. */

import {
  createContext,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from 'react';

export const ROUTES = [
  { key: '/sources', label: '来源', icon: 'sources' },
  { key: '/policy', label: '统一策略', icon: 'sliders' },
  { key: '/configs', label: '配置管理', icon: 'configs' },
  { key: '/generation', label: '生成检查', icon: 'play' },
  { key: '/versions', label: '配置版本', icon: 'download' },
] as const;

export type RouteKey = (typeof ROUTES)[number]['key'];

export const DEFAULT_ROUTE: RouteKey = '/configs';

interface RouterValue {
  pathname: string;
  navigate: (path: string) => void;
}

const RouterContext = createContext<RouterValue>({
  pathname: DEFAULT_ROUTE,
  navigate: () => undefined,
});

export function useRouter(): RouterValue {
  return useContext(RouterContext);
}

export function usePathname(): string {
  return useRouter().pathname;
}

/** Normalize unknown paths onto the configuration page. */
export function resolveRoute(path: string): RouteKey {
  const found = ROUTES.find((route) => route.key === path);
  return found ? found.key : DEFAULT_ROUTE;
}

export function RouterProvider({
  initial = DEFAULT_ROUTE,
  children,
}: {
  initial?: string;
  children: ReactNode;
}) {
  const [pathname, setPathname] = useState<RouteKey>(resolveRoute(initial));
  const value = useMemo<RouterValue>(
    () => ({ pathname, navigate: (path: string) => setPathname(resolveRoute(path)) }),
    [pathname],
  );
  return <RouterContext.Provider value={value}>{children}</RouterContext.Provider>;
}

/**
 * One mounted route: the active page is visible, the others stay in the tree
 * with `hidden` so their state (drafts, conflict cards, expanded editors)
 * survives a navigation.
 */
export function RouteView({
  path,
  children,
}: {
  path: RouteKey;
  children: ReactNode;
}) {
  const pathname = usePathname();
  return (
    <div hidden={pathname !== path} data-pc-testid={`route-${path.slice(1)}`}>
      {children}
    </div>
  );
}
