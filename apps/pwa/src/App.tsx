import { Navigate, Route, Routes } from "react-router-dom";
import { useAuth } from "./auth";
import { Shell } from "./components/Shell";
import { Loading } from "./components/UI";
import { LoginPage } from "./pages/LoginPage";
import { OverviewPage } from "./pages/OverviewPage";
import { ConvertPage } from "./pages/ConvertPage";
import { ActivityPage } from "./pages/ActivityPage";
import { WalletsPage } from "./pages/WalletsPage";
import { WhatsAppPage } from "./pages/WhatsAppPage";

export default function App() {
  const { token, loading } = useAuth();
  if (loading) return <Loading label="Restoring secure session" />;
  if (!token) return <LoginPage />;
  return <Routes>
    <Route element={<Shell />}>
      <Route index element={<OverviewPage />} />
      <Route path="convert" element={<ConvertPage />} />
      <Route path="activity" element={<ActivityPage />} />
      <Route path="wallets" element={<WalletsPage />} />
      <Route path="whatsapp" element={<WhatsAppPage />} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Route>
  </Routes>;
}
