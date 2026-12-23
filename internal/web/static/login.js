// Show password: the checkbox appears only once this script runs, so it never shows without working.
const row = document.querySelector("[data-show-password-row]");
const box = document.getElementById("show-password");
const password = document.getElementById("password");
row.hidden = false;
box.addEventListener("change", () => { password.type = box.checked ? "text" : "password"; });
