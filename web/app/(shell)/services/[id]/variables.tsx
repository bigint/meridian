"use client"

import { useActionState, useState } from "react"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import { Button } from "@/components/ui/button"
import { Field, Hint } from "@/components/ui/field"
import { Table, TableWrap } from "@/components/ui/table"
import { saveVariables } from "../actions"

const initial: FormState = {}

type Row = { key: number; name: string; value: string }

// The Variables tab: an editable table, values hidden until Show, and a box
// to paste a .env into. Saving stages them; they deploy with the next
// Deploy.
export function Variables({
  serviceId,
  vars,
}: {
  serviceId: number
  vars: Record<string, string>
}) {
  const [state, action, pending] = useActionState(
    saveVariables.bind(null, serviceId),
    initial,
  )
  const [shown, setShown] = useState(false)
  const [rows, setRows] = useState<Row[]>(() => {
    const list = Object.entries(vars)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, value], key) => ({ key, name, value }))
    return [...list, { key: list.length, name: "", value: "" }]
  })
  const nextKey = () => Math.max(-1, ...rows.map((r) => r.key)) + 1
  const update = (key: number, change: Partial<Row>) =>
    setRows(rows.map((r) => (r.key === key ? { ...r, ...change } : r)))

  return (
    <form action={action} className="flex flex-col gap-4">
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      {state.errors?.vars && (
        <AlertBox tone="bad" title="Meridian didn't save the variables">
          <ul>
            {state.errors.vars.map((message) => (
              <li key={message}>{message}</li>
            ))}
          </ul>
        </AlertBox>
      )}
      <div className="flex items-center justify-between gap-2">
        <Hint>
          Every value reaches the service as an environment variable. Meridian
          keeps them encrypted and never logs them.
        </Hint>
        <Button
          type="button"
          size="small"
          pressed={shown}
          onClick={() => setShown(!shown)}
        >
          Show
        </Button>
      </div>
      <TableWrap>
        <Table className="w-full">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Value</th>
              <th scope="col" className="text-end">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row, i) => (
              <tr key={row.key}>
                <td>
                  <label htmlFor={`name-${row.key}`} className="sr-only">
                    Name {i + 1}
                  </label>
                  <input
                    type="text"
                    id={`name-${row.key}`}
                    name="name"
                    className="font-mono"
                    placeholder="NAME"
                    autoComplete="off"
                    spellCheck={false}
                    value={row.name}
                    onChange={(e) => update(row.key, { name: e.target.value })}
                  />
                </td>
                <td>
                  <label htmlFor={`value-${row.key}`} className="sr-only">
                    Value of {row.name || `variable ${i + 1}`}
                  </label>
                  <input
                    type={shown ? "text" : "password"}
                    id={`value-${row.key}`}
                    name="value"
                    className="font-mono"
                    autoComplete="off"
                    spellCheck={false}
                    value={row.value}
                    onChange={(e) => update(row.key, { value: e.target.value })}
                  />
                </td>
                <td className="text-end">
                  <Button
                    type="button"
                    variant="plain-danger"
                    size="small"
                    aria-label={`Remove ${row.name || `variable ${i + 1}`}`}
                    onClick={() =>
                      setRows(rows.filter((r) => r.key !== row.key))
                    }
                  >
                    Remove
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      </TableWrap>
      <div>
        <Button
          type="button"
          size="small"
          onClick={() =>
            setRows([...rows, { key: nextKey(), name: "", value: "" }])
          }
        >
          Add variable
        </Button>
      </div>
      <Field
        label="Paste a .env"
        hint="NAME=value lines. They are added to the table, replacing a name it already has."
        name="raw"
        errors={state.errors}
      >
        <textarea
          id="raw"
          name="raw"
          rows={4}
          className="font-mono"
          spellCheck={false}
          placeholder={"DATABASE_URL=postgres://…\nSECRET_KEY=…"}
          defaultValue={state.values?.raw}
        />
      </Field>
      <div>
        <Button type="submit" variant="primary" disabled={pending}>
          Save variables
        </Button>
      </div>
    </form>
  )
}
