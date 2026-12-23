import type { Metadata } from "next";
import { ToolConnectView } from "@/views/tool-connect";

export const metadata: Metadata = { title: "Connect a tool" };

export default function Page() {
  return <ToolConnectView />;
}
