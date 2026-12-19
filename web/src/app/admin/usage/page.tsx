import type { Metadata } from "next";
import { AdminUsageView } from "@/views/admin-usage";

export const metadata: Metadata = { title: "Usage" };

export default function Page() {
  return <AdminUsageView />;
}
