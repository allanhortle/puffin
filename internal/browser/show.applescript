-- Goes to the Chrome tab already on a page, wherever on it that tab is, and
-- answers "shown"; or does nothing, and answers "none".
on isOn(there, page)
	if there is page then return true
	repeat with mark in {"/", "?", "#"}
		if there starts with (page & mark) then return true
	end repeat
	return false
end isOn

on run argv
	set page to item 1 of argv
	if application "Google Chrome" is not running then return "none"
	tell application "Google Chrome"
		-- Front to back, so of several it is the one last looked at.
		repeat with w in windows
			set wid to id of w
			set theres to URL of tabs of w
			set found to 0
			-- The tab in front before the others, for the same reason.
			set now to active tab index of w
			if my isOn(item now of theres, page) then
				set found to now
			else
				repeat with i from 1 to count of theres
					if my isOn(item i of theres, page) then
						set found to i
						exit repeat
					end if
				end repeat
			end if
			if found > 0 then
				if found is not now then set active tab index of window id wid to found
				set index of window id wid to 1
				activate
				return "shown"
			end if
		end repeat
	end tell
	return "none"
end run
