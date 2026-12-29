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
import { BankingPage } from "./pages/BankingPage";
import { CardsPage } from "./pages/CardsPage";
import { BusinessPage } from "./pages/BusinessPage";
import { OperationsPage } from "./pages/OperationsPage";
import { ServicesPage } from "./pages/ServicesPage";
import { PublicInvoicePage } from "./pages/PublicInvoicePage";

export default function App() {
  const { token, loading } = useAuth();
  if (loading) return <Loading label="Restoring secure session" />;
  return <Routes>
    <Route path="/public/invoices/:token" element={<PublicInvoicePage />} />
    {!token ? <Route path="*" element={<LoginPage />} /> : <Route element={<Shell />}>
      <Route index element={<OverviewPage />} />
      <Route path="banking" element={<BankingPage />} />
      <Route path="cards" element={<CardsPage />} />
      <Route path="business" element={<BusinessPage />} />
      <Route path="convert" element={<ConvertPage />} />
      <Route path="activity" element={<ActivityPage />} />
      <Route path="wallets" element={<WalletsPage />} />
      <Route path="whatsapp" element={<WhatsAppPage />} />
      <Route path="operations" element={<OperationsPage />} />
      <Route path="services" element={<ServicesPage />} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Route>}
  </Routes>;
}
