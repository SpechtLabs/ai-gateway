import type { Metadata } from "next";
import { ConfigView } from "@/views/config";

export const metadata: Metadata = { title: "Config" };

export default function Page() {
  return <ConfigView />;
}
