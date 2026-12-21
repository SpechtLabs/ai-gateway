"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { Id, Moment } from "@/components/values";
import { useApi } from "@/lib/api/hooks";
import type { GroupDetail } from "@/lib/api/types.gen";
import { count } from "@/lib/format";
import { provisioningGuide, userHref } from "@/lib/navigation";
import { useNow } from "@/lib/use-now";
import { UsedBy } from "@/views/groups";

export function GroupView() {
  const id = useSearchParams().get("id");
  if (!id) {
    return (
      <Empty title="This link names no group">
        Open one from the <Link href="/admin/groups">list of groups</Link>.
      </Empty>
    );
  }
  return <Detail key={id} id={id} />;
}

function Detail({ id }: { id: string }) {
  const now = useNow();
  const group = useApi<GroupDetail>(`/api/v1/groups/${encodeURIComponent(id)}`);
  return (
    <>
      <PageHeader
        back={{ href: "/admin/groups", label: "Groups" }}
        title={group.data?.name ?? "A group"}
        description={group.data && <Where group={group.data} />}
      />
      <Result from={group} rows={6}>
        {(found) => (
          <>
            <About group={found} now={now} />
            <People group={found} />
          </>
        )}
      </Result>
    </>
  );
}

function Where({ group }: { group: GroupDetail }) {
  return group.source === "scim"
    ? "The identity provider sends this group and who is in it."
    : "A role in the tokens people sign in with. The gateway counts the people whose last token had it.";
}

function About({ group, now }: { group: GroupDetail; now: number }) {
  return (
    <dl className="grid max-w-3xl grid-cols-[9rem_minmax(0,1fr)] gap-x-4 gap-y-1">
      <dt className="text-muted-foreground">Named in</dt>
      <dd>
        {group.usedBy.length ? (
          <UsedBy places={group.usedBy} />
        ) : (
          "No rule in the configuration, so being in this group changes nothing."
        )}
      </dd>
      {group.externalId && (
        <>
          <dt className="text-muted-foreground">External ID</dt>
          <dd className="min-w-0">
            <Id value={group.externalId} what="the external ID" />
            <p className="text-sm text-muted-foreground">
              A rule can name the group by this ID, which stays when the group is renamed. The lists of admins, viewers
              and content readers take only the ID.
            </p>
          </dd>
        </>
      )}
      {group.lastSync && (
        <>
          <dt className="text-muted-foreground">Last changed</dt>
          <dd>
            <Moment time={group.lastSync} now={now} /> by the identity provider
          </dd>
        </>
      )}
    </dl>
  );
}

function People({ group }: { group: GroupDetail }) {
  const { people, members } = group;
  const off = people.filter(({ active }) => !active).length;
  if (members === 0) {
    return (
      <Section title="People">
        <Empty title="Nobody is in this group">
          {group.source === "scim" ? (
            <>
              Assign people to it at the identity provider. <a href={provisioningGuide}>The provisioning guide</a> says
              which members it sends.
            </>
          ) : (
            "Nobody whose last token had this role has sent a request."
          )}
        </Empty>
      </Section>
    );
  }
  return (
    <Section
      title="People"
      description={
        <>
          {members === 1 ? "1 person" : `${count(members)} people`}
          {people.length < members && `, of which the first ${count(people.length)} by name are here`}
          {off > 0 && `. ${off === 1 ? "1 account is" : `${count(off)} accounts are`} turned off`}.
        </>
      }
    >
      <ul className="max-w-5xl columns-1 gap-x-10 sm:columns-2 lg:columns-3">
        {people.map((person) => (
          <li key={person.id} className="break-inside-avoid border-b border-border py-2">
            <Link href={userHref(person.id)} className="link">
              {person.name || person.id}
            </Link>
            {!person.active && <span className="text-critical"> turned off</span>}
          </li>
        ))}
      </ul>
    </Section>
  );
}
