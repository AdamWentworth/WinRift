import runpy
import sys
import unittest
from concurrent.futures import Future
from pathlib import Path
from queue import SimpleQueue
from unittest.mock import Mock, patch


APP_DIR = Path(__file__).resolve().parents[1]
with patch.object(sys, "path", [str(APP_DIR), *sys.path]), patch.dict(sys.modules, {"tkinter": Mock()}):
    app = runpy.run_path(str(APP_DIR / "riot-key-app.py"))

KeyUpdater = app["KeyUpdater"]
PROFILE = "2026/12/15 12:00:00 catalog review: missing strategy profile for Locke (805)\n"
HEADER = "catalog version=16.24.1 champions=173 missing_profiles=1\n"


class RiotKeyAppTests(unittest.TestCase):
    def setUp(self):
        self.popup = app["messagebox"].showwarning
        self.popup.reset_mock()
        # Exercise the completion callbacks without creating any Tk windows.
        self.updater = KeyUpdater.__new__(KeyUpdater)
        self.updater.root = Mock()
        self.updater.executor = Mock()
        self.updater.output = SimpleQueue()
        self.updater.write_log = Mock()
        self.updater.sync_controls = Mock()
        self.updater.status_label = Mock()
        self.updater.status = Mock()
        self.updater.status.get.side_effect = lambda: self.updater.status.set.call_args.args[0]

    def start(self, lines, rollover=True):
        future = Future()
        self.updater.executor.submit.return_value = future
        self.updater.start_task("Updating", Mock(), lambda: self.updater.set_status("Updated.", app["SUCCESS"]),
                                review_rollover=rollover)
        for line in lines:
            self.updater.output.put(line)
        return future

    def poll(self):
        _, callback, on_success = self.updater.root.after.call_args.args
        callback(on_success)

    def test_one_popup_after_completion_and_log_drain(self):
        lines = [HEADER, PROFILE, "catalog review: Stormrazor (3095) new build item, build tags [ad crit damage]\n",
                 "patch rollover catalog warning: catalog 16.24.1 needs review (missing profiles=1, flagged items=1)\n"]
        future = self.start(lines * 2 + ["Archiving\n"] * 2100)
        self.poll()
        self.popup.assert_not_called()
        future.set_result(None)
        while not self.updater.output.empty():
            self.popup.assert_not_called()
            self.poll()
        self.popup.assert_called_once()
        title, body = self.popup.call_args.args
        self.assertEqual(title, "WinRift · Patch 16.24.1 needs review")
        self.assertIs(self.popup.call_args.kwargs["parent"], self.updater.root)
        self.assertEqual(body.count("Locke (805)"), 1)
        self.assertEqual(body.count("Stormrazor (3095)"), 1)
        self.assertNotIn("build tags", body)
        self.assertIn("Locke (805)", self.updater.write_log.call_args.args[0])
        self.assertEqual(self.updater.status_label.configure.call_args.kwargs["foreground"], app["WARNING"])

        self.start(["catalog version=16.25.1 champions=173 missing_profiles=0\n"]).set_result(None)
        self.poll()
        self.start([PROFILE], rollover=False).set_result(None)
        self.poll()
        self.popup.assert_called_once()
        self.assertEqual(self.updater.status_label.configure.call_args.kwargs["foreground"], app["SUCCESS"])

    def test_failed_lookup_is_visible_without_a_champion_list(self):
        self.start(["patch rollover catalog warning: Data Dragon request failed\n"]).set_result(None)
        self.poll()
        self.assertIn("Data Dragon request failed", self.popup.call_args.args[1])

    def test_many_items_are_summarized_with_full_list_in_log(self):
        self.start([f"catalog review: Item {i} ({i}) new build item\n" for i in range(8)]).set_result(None)
        self.poll()
        self.assertIn("3 more in the Update log", self.popup.call_args.args[1])
        self.assertIn("Item 7 (7)", self.updater.write_log.call_args.args[0])

    def test_warning_does_not_hide_failed_update(self):
        self.start([HEADER, PROFILE]).set_exception(app["UpdaterError"]("SSH disconnected."))
        self.poll()
        self.assertIn("SSH disconnected.", self.popup.call_args.args[1])
        self.assertIn("Locke", self.popup.call_args.args[1])
        self.assertEqual(self.updater.status_label.configure.call_args.kwargs["foreground"], app["ERROR"])

    def test_pending_backup_can_report_failure_after_update(self):
        self.updater.update_target = object()
        self.start(["WinRift backup pending: 17.1\n"]).set_result(None)
        self.poll()
        self.popup.assert_not_called()
        future = Future()
        future.set_result("failed")
        self.updater.poll_backup(self.updater.update_target, "17.1", future)
        self.assertIn("17.1", self.popup.call_args.args[1])

    def test_previous_backup_warning_visible_on_key_only_update(self):
        self.start(["WinRift backup warning: Transfer failed.\n"], rollover=False).set_result(None)
        self.poll()
        self.assertIn("Transfer failed.", self.popup.call_args.args[1])
