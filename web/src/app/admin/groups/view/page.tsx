import type { Metadata } from "next";
import { GroupView } from "@/views/group";

export const metadata: Metadata = { title: "Group" };

export default function Page() {
  return <GroupView />;
}
