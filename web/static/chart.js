// Reads aggregate data embedded in #chartdata and draws a two-axis daily chart
// (tokens + cost) with uPlot. No fetch — the data is already in the DOM.
(function () {
  var node = document.getElementById("chartdata");
  var target = document.getElementById("chart");
  if (!node || !target || typeof uPlot === "undefined") return;

  var d;
  try {
    d = JSON.parse(node.textContent);
  } catch (e) {
    return;
  }
  if (!d.x || d.x.length === 0) {
    target.innerHTML = '<p class="subtle">No data to chart.</p>';
    return;
  }

  var data = [d.x, d.tokens, d.cost];

  function size() {
    return { width: target.clientWidth || 720, height: 280 };
  }

  var opts = {
    width: size().width,
    height: 280,
    scales: { x: { time: true } },
    series: [
      {},
      {
        label: "Tokens",
        stroke: "#4f46e5",
        width: 2,
        scale: "tok",
      },
      {
        label: "Cost ($)",
        stroke: "#16a34a",
        width: 2,
        scale: "usd",
      },
    ],
    axes: [
      {},
      { scale: "tok", stroke: "#4f46e5" },
      { scale: "usd", side: 1, stroke: "#16a34a", grid: { show: false } },
    ],
  };

  var plot = new uPlot(opts, data, target);
  window.addEventListener("resize", function () {
    plot.setSize(size());
  });
})();
