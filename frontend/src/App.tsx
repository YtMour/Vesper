import { useEffect } from "react";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AppLayout } from "./components/AppLayout";
import { LoginPage } from "./pages/LoginPage";
import { OverviewPage } from "./pages/OverviewPage";
import { ServersPage } from "./pages/ServersPage";
import { ServerDetailPage } from "./pages/ServerDetailPage";
import { ContainerDetailPage, DockerPage } from "./pages/DockerPage";
import { ComposePage } from "./pages/ComposePage";
import { FirewallPage } from "./pages/FirewallPage";
import { CronjobPage } from "./pages/CronjobPage";
import { FilesPage } from "./pages/FilesPage";
import { ProcessPage } from "./pages/ProcessPage";
import { SnapshotsPage } from "./pages/SnapshotsPage";
import { SystemPage } from "./pages/SystemPage";
import { DatabasePage } from "./pages/DatabasePage";
import { SecurityPage } from "./pages/SecurityPage";
import { SitePage } from "./pages/SitePage";
import { TaskDetailPage, TasksPage } from "./pages/TasksPage";
import { AuditPage } from "./pages/AuditPage";
import { SettingsPage } from "./pages/SettingsPage";
import { UsersPage } from "./pages/UsersPage";
import { useAuth } from "./stores/auth";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: 1,
      staleTime: 5_000,
      refetchOnWindowFocus: false,
    },
  },
});

function Protected({ children }: { children: React.ReactNode }) {
  const me = useAuth((s) => s.me);
  const loaded = useAuth((s) => s.loaded);
  if (!loaded)
    return (
      <div className="flex h-full items-center justify-center text-muted-foreground">
        <span className="inline-block size-5 animate-spin rounded-full border-2 border-border border-t-primary" />
      </div>
    );
  if (!me) return <Navigate to="/login" replace />;
  return <>{children}</>;
}

export default function App() {
  const load = useAuth((s) => s.load);
  useEffect(() => {
    void load();
  }, [load]);

  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <Routes>
          <Route path="/login" element={<LoginPage />} />
          <Route
            element={
              <Protected>
                <AppLayout />
              </Protected>
            }
          >
            <Route path="/" element={<OverviewPage />} />
            <Route path="/servers" element={<ServersPage />} />
            <Route path="/servers/:id" element={<ServerDetailPage />} />
            <Route path="/servers/:id/containers/:target" element={<ContainerDetailPage />} />
            <Route path="/docker" element={<DockerPage />} />
            <Route path="/compose" element={<ComposePage />} />
            <Route path="/firewall" element={<FirewallPage />} />
            <Route path="/cronjobs" element={<CronjobPage />} />
            <Route path="/files" element={<FilesPage />} />
            <Route path="/process" element={<ProcessPage />} />
            <Route path="/snapshots" element={<SnapshotsPage />} />
            <Route path="/system" element={<SystemPage />} />
            <Route path="/databases" element={<DatabasePage />} />
            <Route path="/security" element={<SecurityPage />} />
            <Route path="/sites" element={<SitePage />} />
            <Route path="/tasks" element={<TasksPage />} />
            <Route path="/tasks/:id" element={<TaskDetailPage />} />
            <Route path="/audit" element={<AuditPage />} />
            <Route path="/settings" element={<SettingsPage />} />
            <Route path="/users" element={<UsersPage />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Route>
        </Routes>
      </BrowserRouter>
    </QueryClientProvider>
  );
}