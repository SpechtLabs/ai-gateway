import type { Metadata } from "next";
import { ToolConnectedView } from "@/views/tool-connected";

export const metadata: Metadata = { title: "Connect a tool" };

export default function Page() {
  return <ToolConnectedView />;
}
