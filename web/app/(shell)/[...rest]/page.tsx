import { notFound } from "next/navigation";

// Any address under the shell that no page answers: the shell's not-found
// page, the same one a missing record shows.
const RestPage = (): never => {
  notFound();
};

export default RestPage;
