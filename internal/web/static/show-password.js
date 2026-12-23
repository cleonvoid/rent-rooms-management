// Show password: each checkbox row appears only once this script runs, so it never shows without working.
document.querySelectorAll("[data-show-password-row]").forEach((row) => {
  const box = row.querySelector("[data-show-password]");
  const input = row.parentElement.querySelector("[data-password]");
  row.hidden = false;
  box.addEventListener("change", () => { input.type = box.checked ? "text" : "password"; });
});
