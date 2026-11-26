/** Five local workbench routes; views stay mounted to preserve drafts. */

import { createRoot } from 'react-dom/client';

import { AppShell } from './app/AppShell';
import { RouterProvider, RouteView, DEFAULT_ROUTE } from './app/router';
import { StartupProvider } from './app/startup';
import { ThemeProvider } from './app/ThemeProvider';
import { SourcesPage } from './features/sources/SourcesPage';
import { PolicyEditor } from './features/policy/PolicyEditor';
import { ConfigManager } from './features/configs/ConfigManager';
import { GenerationRunner } from './features/generation/GenerationRunner';
import { VersionManager } from './features/releases/VersionManager';
import { SelfCheckDriver } from './selfcheck-driver';
import './index.css';

function Workbench() {
  return (
    <AppShell>
      <RouteView path="/sources">
        <SourcesPage />
      </RouteView>
      <RouteView path="/policy">
        <PolicyEditor />
      </RouteView>
      <RouteView path="/configs">
        <ConfigManager />
      </RouteView>
      <RouteView path="/generation">
        <GenerationRunner />
      </RouteView>
      <RouteView path="/versions">
        <VersionManager />
      </RouteView>
    </AppShell>
  );
}

const container = document.getElementById('root');
if (!container) throw new Error('#root is missing from the packaged document');

createRoot(container).render(
  <ThemeProvider>
    <RouterProvider initial={DEFAULT_ROUTE}>
      <StartupProvider>
        <Workbench />
        <SelfCheckDriver />
      </StartupProvider>
    </RouterProvider>
  </ThemeProvider>,
);
