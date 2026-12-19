import type { Metadata } from "next";
import { UpstreamsView } from "@/views/upstreams";

export const metadata: Metadata = { title: "Upstreams" };

export default function Page() {
  return <UpstreamsView />;
}
