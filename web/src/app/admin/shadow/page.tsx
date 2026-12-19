import type { Metadata } from "next";
import { ShadowView } from "@/views/shadow";

export const metadata: Metadata = { title: "Shadow runs" };

export default function Page() {
  return <ShadowView />;
}
