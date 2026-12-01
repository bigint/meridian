import { Icon } from "@/components/icon"
import { placeFor } from "@/components/places"

// A place that has no page yet: its header and a note.
export function Place({ pathname }: { pathname: string }) {
  const place = placeFor(pathname)
  return (
    <>
      <header className="page-header">
        <div className="page-header__row">
          <h1 className="page-header__title">{place?.label ?? "Meridian"}</h1>
        </div>
      </header>
      <div className="empty">
        {place && <Icon name={place.icon} />}
        <p className="empty__title">
          This page arrives in a later phase of the rewrite.
        </p>
      </div>
    </>
  )
}
