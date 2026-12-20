import type { Metadata } from "next";
import { GroupsView } from "@/views/groups";

export const metadata: Metadata = { title: "Groups" };

export default function Page() {
  return <GroupsView />;
}
