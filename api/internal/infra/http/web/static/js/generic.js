

/**
 * Global replacement of the native confirm() used by hx-confirm:
 * shows the #confirm-dialog modal and issues the request only on confirmation.
 */
document.addEventListener("htmx:confirm", function (evt) {
	const question = evt.detail.question;
	if (!question) {
		return;
	}
	const dialog = document.getElementById("confirm-dialog");
	if (!dialog || typeof dialog.showModal !== "function") {
		return;
	}
	evt.preventDefault();

	document.getElementById("confirm-dialog-message").textContent = question;
	const labelHolder = evt.detail.elt && evt.detail.elt.closest("[data-confirm-label]");
	const label = labelHolder ? labelHolder.getAttribute("data-confirm-label") : "";
	document.getElementById("confirm-dialog-ok").textContent = label || "Confirm";

	const previousFocus = document.activeElement;
	dialog.returnValue = "";
	dialog.addEventListener("close", function () {
		if (dialog.returnValue === "confirm") {
			evt.detail.issueRequest(true);
		}
		if (previousFocus && previousFocus.isConnected && typeof previousFocus.focus === "function") {
			previousFocus.focus();
		}
	}, { once: true });
	dialog.showModal();
});

/**
 * Delegated clicks: close a notification, open a dialog.
 */
document.addEventListener("click", function (evt) {
	const closer = evt.target.closest("[data-notification-close]");
	if (closer) {
		closer.closest("[data-notification]")?.remove();
		return;
	}
	const opener = evt.target.closest("[data-open-dialog]");
	if (opener) {
		document.getElementById(opener.dataset.openDialog)?.showModal();
	}
});

/**
 * A modal dialog hides the notifications behind its backdrop: close it once its request is over,
 * success or failure (the form keeps its values unless it resets itself).
 */
document.addEventListener("htmx:afterRequest", function (evt) {
	const elt = evt.detail.elt;
	if (elt.matches("form")) {
		elt.closest("dialog[open]")?.close();
	}
});

/**
 * A dialog swapped into the page (e.g. the wallet recovery seed) opens itself, and removes itself
 * once closed so a secret it may hold never lingers in the DOM.
 */
document.addEventListener("htmx:load", function (evt) {
	evt.target.querySelectorAll("dialog[data-auto-open]").forEach(function (dialog) {
		if (!dialog.open) {
			dialog.showModal();
		}
	});
});

document.addEventListener("close", function (evt) {
	if (evt.target.matches?.("dialog[data-remove-on-close]")) {
		evt.target.remove();
	}
}, true);

/**
 * A notification closes by itself after 10 s, but not while it is hovered or focused.
 */
const NOTIFICATION_LIFETIME_MS = 10000;

function autoClose(notification) {
	let timer;
	const stop = () => clearTimeout(timer);
	const start = () => {
		stop();
		timer = setTimeout(() => notification.remove(), NOTIFICATION_LIFETIME_MS);
	};
	notification.addEventListener("mouseenter", stop);
	notification.addEventListener("focusin", stop);
	// leaving one way does not restart the timer while the other still holds
	notification.addEventListener("mouseleave", () => notification.matches(":focus-within") || start());
	notification.addEventListener("focusout", () => notification.matches(":hover") || start());
	start();
}

// #notifications is never swapped: one observer covers every page of the tab
document.addEventListener("DOMContentLoaded", function () {
	const area = document.getElementById("notifications");
	if (!area) {
		return;
	}
	new MutationObserver((mutations) => mutations.forEach((mutation) => mutation.addedNodes.forEach((node) => {
		if (node.matches?.("[data-notification]")) {
			autoClose(node);
		}
	}))).observe(area, { childList: true });
});
