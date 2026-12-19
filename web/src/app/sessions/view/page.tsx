import type { Metadata } from "next";
import { SessionView } from "@/views/session";

export const metadata: Metadata = { title: "Session" };

export default function Page() {
  return <SessionView />;
}
