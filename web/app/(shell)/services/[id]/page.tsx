import type { Metadata } from "next"
import { AutoRefresh } from "@/components/auto-refresh"
import { AlertBox } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { param } from "@/lib/drift"
import { Deployments } from "./deployments"
import { ServiceHeader, tabOf } from "./service-header"
import { ServiceSettings } from "./settings"
import { Variables } from "./variables"

export const metadata: Metadata = { title: "Service · Meridian" }

// A service: its deployments, variables and settings, one tab at a time.
// Logs are a page of their own, /services/<id>/logs.
export default async function ServicePage({
  params,
  searchParams,
}: {
  params: Promise<{ id: string }>
  searchParams: Promise<{ tab?: string | string[] }>
}) {
  const id = idParam((await params).id)
  const tab = tabOf(param((await searchParams).tab))
  const path =
    tab === "deployments" ? `/services/${id}` : `/services/${id}?tab=${tab}`
  const client = await api()
  const [service, list] = await Promise.all([
    client.GET("/api/services/{id}", { params: { path: { id } } }),
    client.GET("/api/services/{id}/deployments", { params: { path: { id } } }),
  ])
  const detail = pageData(service, path)
  const { deployments } = pageData(list, path)
  const variables =
    tab === "variables"
      ? await client.GET("/api/services/{id}/variables", {
          params: { path: { id } },
        })
      : null

  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <ServiceHeader service={detail} deployments={deployments} tab={tab} />
      {tab === "deployments" && (
        <Deployments service={detail} deployments={deployments} />
      )}
      {tab === "variables" &&
        (variables?.response.status === 409 ? (
          <AlertBox tone="warn" title="Variables need MERIDIAN_SECRETS_KEY">
            <p>Meridian keeps them encrypted with it. Set it, then restart.</p>
          </AlertBox>
        ) : (
          <Variables
            serviceId={detail.id}
            vars={pageData(variables!, path).vars}
          />
        ))}
      {tab === "settings" && <ServiceSettings service={detail} />}
    </div>
  )
}
