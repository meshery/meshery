function displayErrorCode() {
  const rawHash = window.location.hash.substring(1);
  if (!rawHash) {
    return;
  }

  let hash = rawHash;
  try {
    hash = decodeURIComponent(rawHash);
  } catch (e) {
    // Keep rawHash if it cannot be URI-decoded
  }

  const errorRow = document.getElementById(hash) || document.getElementById(rawHash);
  if (!errorRow) {
    return;
  }

  const parentRow = errorRow.closest("tr");
  if (!parentRow) {
    return;
  }

  setErrorDetailsExpanded(parentRow, true);
}

function setErrorDetailsExpanded(parentRow, expanded) {
  const detailsId = parentRow.dataset.detailsId;
  if (!detailsId) {
    return;
  }

  const hiddenRow = document.getElementById(detailsId);
  if (!hiddenRow) {
    return;
  }

  if (expanded === undefined) {
    expanded = hiddenRow.style.visibility !== "visible";
  }
  hiddenRow.style.display = expanded ? "table-row" : "none";
  hiddenRow.style.visibility = expanded ? "visible" : "hidden";
  const toggle = parentRow.querySelector(".error-details-toggle");
  if (toggle) toggle.setAttribute("aria-expanded", String(expanded));
}

document.addEventListener("click", function (event) {
  const row = event.target.closest("tr[data-details-id]");
  if (!row || event.target.closest("a")) return;

  setErrorDetailsExpanded(row);
});

document.addEventListener("DOMContentLoaded", displayErrorCode);
window.addEventListener("hashchange", displayErrorCode);
