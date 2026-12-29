import { NavLink, Outlet } from "react-router-dom";
import { ArrowLeftRight, BriefcaseBusiness, ChartCandlestick, Clock3, CreditCard, Fingerprint, Landmark, LayoutDashboard, LayoutGrid, LogOut, ShieldCheck, TrendingUp, WalletCards } from "lucide-react";
import { applicationEnvironment, useAuth } from "../auth";

const navigation = [
  { to: "/", label: "Overview", icon: LayoutDashboard },
  { to: "/banking", label: "Banking", icon: Landmark },
  { to: "/cards", label: "Cards", icon: CreditCard },
  { to: "/business", label: "Business", icon: BriefcaseBusiness },
  { to: "/convert", label: "Convert", icon: ArrowLeftRight },
  { to: "/exchange", label: "Exchange", icon: ChartCandlestick },
  { to: "/institutional", label: "Institutional", icon: TrendingUp },
  { to: "/wallets", label: "Wallets", icon: WalletCards },
  { to: "/activity", label: "Activity", icon: Clock3 },
  { to: "/security", label: "Security", icon: Fingerprint },
];
const mobileNavigation = [navigation[0]!, navigation[1]!, navigation[4]!, navigation[3]!, { to: "/services", label: "More", icon: LayoutGrid }];

export function Shell() {
  const { user, logout } = useAuth();
  const operations = user?.roles.some((role) => role !== "customer");
  return <div className="app-shell">
    <aside className="sidebar">
      <NavLink to="/" className="brand" aria-label="Anytime home"><span className="brand-mark">A</span><span>ANYTIME<small>OPEN FINANCE</small></span></NavLink>
      <div className="environment-badge"><span />{applicationEnvironment.toUpperCase()} ENVIRONMENT</div>
      <nav aria-label="Primary navigation">
        {navigation.map(({ to, label, icon: Icon }) => (
          <NavLink key={to} to={to} end={to === "/"} className={({ isActive }) => isActive ? "nav-link active" : "nav-link"}>
            <Icon size={18} /><span>{label}</span>
          </NavLink>
        ))}
        {operations && (
          <NavLink to="/operations" className={({ isActive }) => isActive ? "nav-link active" : "nav-link"}>
            <ShieldCheck size={18} /><span>Operations</span>
          </NavLink>
        )}
        <NavLink to="/services" className={({ isActive }) => isActive ? "nav-link active" : "nav-link"}>
          <LayoutGrid size={18} /><span>Services</span>
        </NavLink>
      </nav>
      <div className="sidebar-account"><span className="avatar">{user?.fullName.split(" ").map((part) => part[0]).join("")}</span><div><strong>{user?.fullName}</strong><small>{user?.email}</small></div><button onClick={logout} title="Sign out" aria-label="Sign out"><LogOut size={18} /></button></div>
    </aside>
    <main className="main-content"><div className="mobile-brand"><NavLink to="/" className="brand" aria-label="Anytime home"><span className="brand-mark">A</span><span>ANYTIME</span></NavLink><div className="mobile-session"><span className="sandbox-tag">{applicationEnvironment.toUpperCase()}</span><button className="mobile-logout" onClick={logout} aria-label="Sign out" title="Sign out"><LogOut size={18} /></button></div></div><Outlet /></main>
    <nav className="mobile-nav" aria-label="Mobile navigation">{mobileNavigation.map(({ to, label, icon: Icon }) => <NavLink key={to} to={to} end={to === "/"} className={({ isActive }) => isActive ? "active" : ""}><Icon size={20} /><span>{label}</span></NavLink>)}</nav>
  </div>;
}
