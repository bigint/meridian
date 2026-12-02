"use client"

import { useActionState } from "react"
import { FieldErrors } from "@/components/form-errors"
import type { FormState } from "@/lib/api/action"
import { locateServer } from "../actions"
import { Button } from "@/components/ui/button"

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
    <form action={action} className="filters">
      <div className="field">
        <label htmlFor="latitude">Latitude</label>
        <input
          type="number"
          id="latitude"
          name="latitude"
          step="any"
          min={-90}
          max={90}
          defaultValue={value("latitude", latitude)}
        />
        <FieldErrors errors={state.errors} name="latitude" />
      </div>
      <div className="field">
        <label htmlFor="longitude">Longitude</label>
        <input
          type="number"
          id="longitude"
          name="longitude"
          step="any"
          min={-180}
          max={180}
          defaultValue={value("longitude", longitude)}
        />
        <FieldErrors errors={state.errors} name="longitude" />
      </div>
      <Button type="submit" disabled={pending}>
        Save location
      </Button>
      {state.error && <p className="txt-small txt-bad">{state.error}</p>}
    </form>
  )
}
