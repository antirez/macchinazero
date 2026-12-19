-- Keep custom artwork in the same snapshot as the visible role lists.
-- Missing artwork falls back to the username-based avatar in Go.
local function roleAvatars(p,...)
    local avatars = {}
    for _,names in ipairs({...}) do
        for _,name in ipairs(names) do
            local art = redis.call('HGET',p..'u:'..name,'avatar')
            if art then
                avatars[#avatars+1] = name
                avatars[#avatars+1] = art
            end
        end
    end
    return avatars
end
