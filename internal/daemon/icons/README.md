# Status icons

One PNG for each status word a Stream Deck key can show, named for it.

They are from [1-bit Pixel Icons](https://nikoichu.itch.io/pixel-icons) by
[Nikoichu](https://nikoichu.itch.io), marked CC0 1.0: no restrictions on use,
and credited here because the author asks for it.

Each is a 16×16 sprite as the pack ships it, under the name of the status it
stands for. puffin crops it to its drawing, centres it, scales it up in whole
pixels, and colours its white fill; its black lines are left clear, as they
would vanish on a dark key anyway.

| Word | Sprite |
| ---- | ------ |
| ready | Software_Email_Message_Unread_Closed |
| building | Tools_Crafting_Smithing_Hammer |
| checking | Software_Hourglass_Sand_Time_Wait |
| waiting | Software_Clock_Time_Wait_2 |
| blocked | Tools_Crafting_Smithing_Hammer, as building is: the colour tells them apart |
| failing | Software_Warning_Sign_Circle_Crossout_Error_Bug_Crash |
| conflict | Software_Warning_Sign_Triangle_Exclaimation_Mark_Error |
| changes | Software_Speech_Bubble_Exclaimation_Mark_Quest_New |
| comments | Software_Speech_Bubble_Three_Dots_Dialogue |
| queued | Software_Email_Message_Forward_Send |
| merged | Software_Email_Message_Send_Paper_Plane |
| closed | Software_Sign_Crossout_Cancel_Forbidden_Illegal_1 |
| unknown | Software_Warning_Sign_Circle_Question_Mark_Help |
| review | Software_Speech_Bubble_Question_Mark_Quest_Return_Finished |
| updated | Software_Speech_Bubble_A_Language_Localization |
| reviewed | Emoji_Hand_Thumbs_Up |
| draft | Software_File_Document_Page_Text_Word |
| local | Software_File_Document_Page_Blank |
| here | Software_File_Folder_Directory_Explorer |
| snoozed | RPG_Debuff_Zzz_Sleep_Status |
| setup | Software_Options_Settings_Tools_Mechanics_Wrench |
| new | Software_Speech_Bubble_Exclaimation_Mark_Quest_New |
| broken | Software_Bug_Insect_Cockroach_Error_Report |
| quiet | Media_Eyeball_Vision_Closed_Sleeping |
| key-snooze | RPG_Debuff_Zzz_Sleep_Status |
| key-wake | Weather_Sun_Holy_Light_Rays_Summer_Season |
| key-approve | Emoji_Hand_Thumbs_Up |
| key-mic | Media_Microphone_Voice_Audio_Recording |
| key-mic-on | Media_Microphone_Voice_Audio_Recording_On |
| key-muted | Media_Microphone_Voice_Audio_Recording_Off_Disabled |
| key-ticket | Software_Shopping_Purchase_Receipt_Prices |
| key-settings | Software_Options_Settings_Cogwheel_Gear_Mechanics |
| key-enter | Controller_Button_A |
| key-page | Controller_Buttons_Start_Next_Play |
| key-page-back | Controller_Buttons_Back_Previous_Menu |
| key-controls | Controller_Gamepad |
| key-new | RPG_Magic_Mana_Hearth_Stone |
| key-start | Software_Signs_Checkmark_Checkbox_Ticked_Todo |
| key-close | RPG_Creature_Archetypes_Undead_Skull_Death |
| key-sweep | Tools_Crafting_Broom_Sweeping_Cleaning |

| agent-working | RPG_Magic_Sparkles_Enchantment |
| agent-waiting | Software_Warning_Sign_Circle_Question_Mark_Help |
| loading-1, -2, -3 | Software_Hourglass_Sand_Time_Wait_Top, _Middle, _Bottom: a review being got ready, a frame a second |

Each is a character in puffin's own font too: a new one needs a line in
`internal/glyph/glyphs.txt`.

The `key-` ones are for the fixed keys rather than a status. The `agent-`
ones take the place of a task's status while its agent works or asks.
