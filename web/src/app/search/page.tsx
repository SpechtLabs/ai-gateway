import type { Metadata } from "next";
import { SearchView } from "@/views/search";

export const metadata: Metadata = { title: "Search" };

export default function Page() {
  return <SearchView />;
}
