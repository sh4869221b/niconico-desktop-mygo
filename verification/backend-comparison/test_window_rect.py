import unittest

from window_rect import player_title_matches


class WindowRectTests(unittest.TestCase):
    def test_native_preflight_selects_loaded_player_not_main_or_loading_title(self):
        self.assertTrue(player_title_matches("合成タイトル ・ Niconico Desktop MyGo", True))
        self.assertFalse(player_title_matches("Niconico Desktop MyGo v0.0.0", True))
        self.assertFalse(player_title_matches("Niconico Desktop MyGo ・ 独自プレーヤー", True))
        self.assertFalse(player_title_matches("合成タイトル · Niconico Desktop MyGo", True))
        self.assertFalse(player_title_matches("合成 HLS · master.m3u8 ・ Niconico Desktop MyGo", True))
        self.assertFalse(player_title_matches("合成タイトル ・ Niconico Desktop MyGo", False))
        self.assertTrue(player_title_matches("合成 HLS · master.m3u8 ・ Niconico Desktop MyGo", False))
