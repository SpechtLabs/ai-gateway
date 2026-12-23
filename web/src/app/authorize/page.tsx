import type { Metadata } from "next";
import { AuthorizeView } from "@/views/authorize";

export const metadata: Metadata = { title: "Allow a program" };

export default function Page() {
  return <AuthorizeView />;
}
