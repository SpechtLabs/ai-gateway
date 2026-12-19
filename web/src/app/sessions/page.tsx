import type { Metadata } from "next";
import { SessionsView } from "@/views/sessions";

export const metadata: Metadata = { title: "Sessions" };

export default function Page() {
  return <SessionsView />;
}
