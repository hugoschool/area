import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";

function Counter() {
    const [count, setCount] = useState(0);

    return (
        <button type="button" onClick={() => setCount((value) => value + 1)}>
            Count: {count}
        </button>
    );
}

describe("frontend test framework", () => {
    it("renders a component and handles a user interaction", async () => {
        const user = userEvent.setup();
        render(<Counter />);

        const button = screen.getByRole("button", { name: "Count: 0" });
        expect(button).toBeInTheDocument();

        await user.click(button);

        expect(button).toHaveTextContent("Count: 1");
    });
});
