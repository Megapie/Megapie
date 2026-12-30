// Headless WebKit does not hide a page when another tab is brought to front.
module.exports = function installVisibility(page) {
  return page.evaluate(() => {
    window.setTabVisible = (visible) => {
      if (visible === !document.hidden) return;
      Object.defineProperties(document, {
        hidden: { configurable: true, value: !visible },
        visibilityState: { configurable: true, value: visible ? "visible" : "hidden" },
      });
      document.dispatchEvent(new Event("visibilitychange"));
    };
  });
};
