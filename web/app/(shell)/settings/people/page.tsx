import type { Metadata } from "next"
import { ConfirmButton } from "@/components/confirm-button"
import { Badge, PageHeader, TimeAgo, TitledSection } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { removePerson, withdrawInvite } from "./actions"
import { InviteForm } from "./invite-form"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"
import { Card, CardBody, CardHeader } from "@/components/ui/card"
import { Split, SplitAside, SplitMain } from "@/components/ui/split"

export const metadata: Metadata = { title: "People · Meridian" }

export default async function PeoplePage() {
  const people = pageData(
    await (await api()).GET("/api/people"),
    "/settings/people",
  )
  return (
    <>
      <PageHeader
        title="People"
        meta="Everyone here can do everything. Each person signs in as themselves, and Activity says who did what."
      />
      <Split>
        <SplitMain as="div" className="flex flex-col gap-5">
          <TitledSection title="People" count={people.users.length}>
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Name</th>
                    <th scope="col">Email</th>
                    <th scope="col">Joined</th>
                    <th scope="col" className="text-end">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {people.users.map((person) => (
                    <tr key={person.id}>
                      <th scope="row" className="whitespace-nowrap">
                        {person.display_name}
                        {person.you && (
                          <>
                            {" "}
                            <Badge>you</Badge>
                          </>
                        )}
                      </th>
                      <td className="whitespace-nowrap">
                        {person.email_address}
                      </td>
                      <td className="whitespace-nowrap">
                        <TimeAgo time={person.created_at} />
                      </td>
                      <td className="text-end">
                        {!person.you && (
                          <form action={removePerson.bind(null, person.id)}>
                            <ConfirmButton
                              message={`Remove ${person.display_name}? They are signed out everywhere.`}
                              variant="plain-danger"
                              size="small"
                            >
                              Remove
                            </ConfirmButton>
                          </form>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>

          <TitledSection title="Open invites" count={people.invites.length}>
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Email</th>
                    <th scope="col">Expires</th>
                    <th scope="col" className="text-end">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {people.invites.map((invite) => (
                    <tr key={invite.id}>
                      <th scope="row" className="whitespace-nowrap">
                        {invite.email}
                      </th>
                      <td className="whitespace-nowrap">
                        <TimeAgo time={invite.expires_at} />
                      </td>
                      <td className="text-end">
                        <form action={withdrawInvite.bind(null, invite.id)}>
                          <ConfirmButton
                            message={`Withdraw the invite to ${invite.email}? Its link stops working.`}
                            variant="plain-danger"
                            size="small"
                          >
                            Withdraw
                          </ConfirmButton>
                        </form>
                      </td>
                    </tr>
                  ))}
                  {people.invites.length === 0 && (
                    <EmptyRow columns={3}>No open invites.</EmptyRow>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>
        </SplitMain>
        <SplitAside as="div">
          <Card>
            <CardHeader>Invite someone</CardHeader>
            <CardBody>
              <InviteForm />
            </CardBody>
          </Card>
        </SplitAside>
      </Split>
    </>
  )
}
