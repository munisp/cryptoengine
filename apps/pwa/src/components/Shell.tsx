import { NavLink, Outlet } from "react-router-dom";
import { ArrowLeftRight, Clock3, LayoutDashboard, LogOut, MessageCircle, WalletCards } from "lucide-react";
import { useAuth } from "../auth";

const navigation = [
  { to: "/", label: "Overview", icon: LayoutDashboard },
  { to: "/convert", label: "Convert", icon: ArrowLeftRight },
  { to: "/activity", label: "Activity", icon: Clock3 },
  { to: "/wallets", label: "Wallets", icon: WalletCards },
  { to: "/whatsapp", label: "WhatsApp", icon: MessageCircle }
];

export function Shell() {
  const { user, logout } = useAuth();
  return <div className="app-shell">
    <aside className="sidebar">
      <NavLink to="/" className="brand" aria-label="Anytime home"><span className="brand-mark">A</span><span>ANYTIME<small>OPEN FINANCE</small></span></NavLink>
      <div className="environment-badge"><span />SANDBOX ENVIRONMENT</div>
      <nav aria-label="Primary navigation">{navigation.map(({ to, label, icon: Icon }) => <NavLink key={to} to={to} end={to === "/"} className={({ isActive }) => isActive ? "nav-link active" : "nav-link"}><Icon size={19} /><span>{label}</span></NavLink>)}</nav>
      <div className="sidebar-account"><span className="avatar">{user?.fullName.split(" ").map((part) => part[0]).join("")}</span><div><strong>{user?.fullName}</strong><small>{user?.email}</small></div><button onClick={logout} title="Sign out" aria-label="Sign out"><LogOut size={18} /></button></div>
    </aside>
    <main className="main-content"><div className="mobile-brand"><NavLink to="/" className="brand" aria-label="Anytime home"><span className="brand-mark">A</span><span>ANYTIME</span></NavLink><div className="mobile-session"><span className="sandbox-tag">SANDBOX</span><button className="mobile-logout" onClick={logout} aria-label="Sign out" title="Sign out"><LogOut size={18} /></button></div></div><Outlet /></main>
    <nav className="mobile-nav" aria-label="Mobile navigation">{navigation.map(({ to, label, icon: Icon }) => <NavLink key={to} to={to} end={to === "/"} className={({ isActive }) => isActive ? "active" : ""}><Icon size={20} /><span>{label}</span></NavLink>)}</nav>
  </div>;
}
