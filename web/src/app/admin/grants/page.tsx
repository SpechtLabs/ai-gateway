import type { Metadata } from "next";
import { GrantsView } from "@/views/grants";

export const metadata: Metadata = { title: "Grants" };

export default function Page() {
  return <GrantsView />;
}
