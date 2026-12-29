import { useEffect, useState } from "react";
import type { ActivityItem } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { ActivityList, InlineMessage, Loading, PageHeader } from "../components/UI";

export function ActivityPage() {
  const { token } = useAuth();
  const [items, setItems] = useState<ActivityItem[] | null>(null);
  const [filter, setFilter] = useState("all");
  const [error, setError] = useState("");
  useEffect(() => {
    if (!token) return;
    api.activity(token).then((result) => setItems(result.items)).catch((cause) => setError(cause instanceof Error ? cause.message : "Could not load activity"));
  }, [token]);
  return <div className="page-stack"><PageHeader title="Activity" description="Every customer-balance movement, linked to its immutable ledger transaction." />
    <div className="filter-bar" role="group" aria-label="Filter activity">{[["all", "All"], ["credit", "Money in"], ["debit", "Money out"]].map(([value, label]) => <button key={value} className={filter === value ? "filter-dot active" : "filter-dot"} onClick={() => setFilter(value ?? "all")} aria-pressed={filter === value}><span />{label}</button>)}</div>
    {error ? <InlineMessage tone="error">{error}</InlineMessage> : items ? <ActivityList items={items} filter={filter} /> : <Loading label="Loading ledger activity" />}
  </div>;
}
