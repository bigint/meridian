"use client"

import { useActionState } from "react"
import type { FormState } from "@/lib/api/action"
import { locateServer } from "../actions"
import { Button } from "@/components/ui/button"
import { Field, Filters } from "@/components/ui/field"

const initial: FormState = {}

export function LocationForm({
  id,
  latitude,
  longitude,
}: {
  id: number
  latitude: number | null
  longitude: number | null
}) {
  const [state, action, pending] = useActionState(
    locateServer.bind(null, id),
    initial,
  )
  const value = (name: "latitude" | "longitude", saved: number | null) =>
    state.values?.[name] ?? (saved === null ? "" : String(saved))
  return (
    <Filters action={action}>
      <Field label="Latitude" name="latitude" errors={state.errors}>
        <input
          type="number"
          id="latitude"
          name="latitude"
          step="any"
          min={-90}
          max={90}
          defaultValue={value("latitude", latitude)}
        />
      </Field>
      <Field label="Longitude" name="longitude" errors={state.errors}>
        <input
          type="number"
          id="longitude"
          name="longitude"
          step="any"
          min={-180}
          max={180}
          defaultValue={value("longitude", longitude)}
        />
      </Field>
      <Button type="submit" disabled={pending}>
        Save location
      </Button>
      {state.error && <p className="txt-small txt-bad">{state.error}</p>}
    </Filters>
  )
}
