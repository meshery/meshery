import React from "react";
import { render } from "@testing-library/react";
import CatalogChart from "./Chart";

const mockBBChart = jest.fn(() => null);
jest.mock("../Chart/BBChart", () => (props) => mockBBChart(props));
jest.mock("billboard.js", () => ({ bar: () => "bar" }));

const countsByTopic = () => {
  const [{ options }] = mockBBChart.mock.calls.at(-1);
  const [[, ...topics], ...series] = options.data.columns;
  return Object.fromEntries(
    series.map(([name, ...counts]) => [
      name,
      Object.fromEntries(
        topics.map((topic, i) => [topic, counts[i]]).filter(([, n]) => n > 0),
      ),
    ]),
  );
};

describe("CatalogChart", () => {
  beforeEach(() => mockBBChart.mockClear());

  it("counts designs and filters by their catalogData type", () => {
    render(
      <CatalogChart
        pattern={{
          patterns: [
            { catalogData: { type: "security" } },
            { catalogData: { type: "security" } },
            { catalogData: { type: "custom" } },
            { catalogData: {} },
          ],
        }}
        filter={{ filters: [{ catalogData: { type: "deployment" } }] }}
      />,
    );

    expect(countsByTopic()).toEqual({
      Designs: { Security: 2, Custom: 1 },
      Filters: { Deployment: 1 },
    });
  });

  it.each([
    ["has not loaded", null],
    ["has no content list", {}],
  ])("renders an empty chart when the catalog %s", (_, content) => {
    render(<CatalogChart pattern={content} filter={content} />);

    expect(countsByTopic()).toEqual({ Designs: {}, Filters: {} });
  });
});
