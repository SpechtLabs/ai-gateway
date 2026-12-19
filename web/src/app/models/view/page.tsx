import type { Metadata } from "next";
import { ModelView } from "@/views/model";

export const metadata: Metadata = { title: "Model" };

export default function Page() {
  return <ModelView />;
}
