import type { Metadata } from "next";
import { ToolReviewView } from "@/views/tool-review";

export const metadata: Metadata = { title: "Review tools" };

export default function Page() {
  return <ToolReviewView />;
}
