import type { Metadata } from "next";
import { ToolsView } from "@/views/tools";

export const metadata: Metadata = { title: "Tools" };

export default function Page() {
  return <ToolsView />;
}
