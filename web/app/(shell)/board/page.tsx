import type { Metadata } from "next"
import { BoardView } from "../board-view"

export const metadata: Metadata = { title: "Board · Meridian" }

export default function BoardPage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>
}) {
  return <BoardView path="/board" searchParams={searchParams} />
}
