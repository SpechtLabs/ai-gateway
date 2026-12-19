"use client";

import { Segmented } from "@/components/segmented";
import { useMe, useScope } from "@/components/session-context";

const options = [
  { value: "me", label: "Mine" },
  { value: "all", label: "Everyone" },
] as const;

export function ScopePicker() {
  const { canView } = useMe();
  const { everyone, setEveryone } = useScope();
  if (!canView) return null;
  return (
    <Segmented
      label="Whose usage"
      value={everyone ? "all" : "me"}
      options={options}
      onChange={(value) => setEveryone(value === "all")}
    />
  );
}
