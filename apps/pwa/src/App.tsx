import { lazy, Suspense } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { useAuth } from "./auth";
import { Shell } from "./components/Shell";
import { Loading } from "./components/UI";
import { LoginPage } from "./pages/LoginPage";
import { OverviewPage } from "./pages/OverviewPage";
import { ConvertPage } from "./pages/ConvertPage";
import { ActivityPage } from "./pages/ActivityPage";
import { WhatsAppPage } from "./pages/WhatsAppPage";
import { BankingPage } from "./pages/BankingPage";
import { CardsPage } from "./pages/CardsPage";
import { BusinessPage } from "./pages/BusinessPage";
import { OperationsPage } from "./pages/OperationsPage";
import { ServicesPage } from "./pages/ServicesPage";
import { PublicInvoicePage } from "./pages/PublicInvoicePage";
import { SecurityPage } from "./pages/SecurityPage";
const WalletsPage = lazy(() => import("./pages/WalletsPage").then((module) => ({ default: module.WalletsPage })));
const ExchangePage = lazy(() => import("./pages/ExchangePage").then((module) => ({ default: module.ExchangePage })));
const InstitutionalPage = lazy(() => import("./pages/InstitutionalPage").then((module) => ({ default: module.InstitutionalPage })));

export default function App() {
  const { token, loading } = useAuth();
  if (loading) return <Loading label="Restoring secure session" />;
  return <Suspense fallback={<Loading label="Loading workspace" />}><Routes>
    <Route path="/public/invoices/:token" element={<PublicInvoicePage />} />
    {!token ? <Route path="*" element={<LoginPage />} /> : <Route element={<Shell />}>
      <Route index element={<OverviewPage />} />
      <Route path="banking" element={<BankingPage />} />
      <Route path="cards" element={<CardsPage />} />
      <Route path="business" element={<BusinessPage />} />
      <Route path="convert" element={<ConvertPage />} />
      <Route path="activity" element={<ActivityPage />} />
      <Route path="wallets" element={<WalletsPage />} />
      <Route path="exchange" element={<ExchangePage />} />
      <Route path="institutional" element={<InstitutionalPage />} />
      <Route path="whatsapp" element={<WhatsAppPage />} />
      <Route path="operations" element={<OperationsPage />} />
      <Route path="services" element={<ServicesPage />} />
      <Route path="security" element={<SecurityPage />} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Route>}
  </Routes></Suspense>;
}
