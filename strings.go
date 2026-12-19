package bete

const (
	stringInvalidCommand                  = "Sorry, I didn't recognise that command."
	stringETACommandPrompt                = "Send me the bus stop code you wish to see arrivals for, optionally followed by services to filter by. For example: \"96049 5 24\""
	stringErrorSorry                      = "Oh no, Something went wrong! Sorry about that, we're looking into it."
	stringAddFavouritePromptForName       = "Adding the query %q to your favourites with a custom name. Send me the name for this query."
	stringAddFavouritePromptForQuery      = "Send me the ETA query you wish to save as a favourite."
	stringAddFavouriteSuggestName         = "Adding the query %q to your favourites. What would you like to name it?"
	stringAddFavouriteAdded               = "Added the query %q to your favourites as %q!"
	stringCallbackRefresh                 = "Refresh"
	stringCallbackResend                  = "Resend"
	stringFavouritesAddNew                = "Add a new favourite"
	stringFavouritesHide                  = "Hide favourites keyboard"
	stringFavouritesDelete                = "Delete an existing favourite"
	stringFavouritesSetCustomName         = "Set a custom name"
	stringFavouritesShow                  = "Show favourites keyboard"
	stringFavouritesChooseAction          = "What would you like to do?"
	stringFavouritesOnlyPrivateChat       = "Sorry, you can only manage your favourites in a private chat."
	stringDeleteFavouriteDeleted          = "Removed %s from your favourites!"
	stringDeleteFavouritesNoFavourites    = "Oops, you don't have any favourites to delete! How about creating one first?"
	stringDeleteFavouritesChoose          = "Select a favourite to delete it:"
	stringShowFavouritesNoFavourites      = "Oops, you haven't added any favourites yet! How about creating one first?"
	stringShowFavouritesShowing           = "Showing favourites keyboard"
	stringHideFavouritesHiding            = "Hiding favourites keyboard"
	stringQueryContainsInvalidCharacters  = "An ETA query should contain only letters and numbers."
	stringQueryShouldStartWithBusStopCode = "An ETA query should start with a 5-digit bus stop code."
	stringQueryTooLong                    = "An ETA query should be less than 20 characters long (sorry about that)."
	stringRefreshETAsUpdated              = "ETAs updated!"
	stringResendETAsSent                  = "ETAs sent!"
	stringSomethingWentWrong              = "Something went wrong!"
	stringFormatSwitchSummary             = "Show arriving bus summary"
	stringFormatSwitchDetails             = "Show arriving bus details"
	stringWelcomeMessage                  = `Hi %s,

Bus Eta Bot tells you when your bus will arrive!

To get started immediately, send me a 5-digit bus stop code like "02151".

If you've got a little more time, use the button below to take a guided tour of Bus Eta Bot's features. 

I hope that you will find Bus Eta Bot useful! For questions or feedback, feel free to reach out to @jiayu.

To see what Bus Eta Bot stores about you, or to download or delete it, send /privacy.`
	stringAboutMessage = `Bus Eta Bot is an open-source project on GitHub: https://github.com/yi-jiayu/bete

The currently deployed version of Bus Eta Bot is: <a href="https://github.com/yi-jiayu/bete/tree/%s">%s</a>

Privacy policy: /privacy`
	// myDataURL is the web page where users log in with Telegram to download or delete their data.
	myDataURL               = "https://bus.jiayu.io/"
	stringPrivacyDataButton = "Download or delete my data"
	// stringPrivacyMessage must stay true to what the bot stores: favourites, user_activity and logUpdate.
	stringPrivacyMessage = `<b>Privacy policy</b>

Bus Eta Bot is run by @jiayu in Singapore.

<b>What is stored</b>
• Your Telegram user ID.
• Your favourites.
• What you use the bot for, and when: the bus stops you check, refresh or resend, what you type in inline mode, and the stops you pick after sharing a location. Your location itself is not stored.

Your name and the text of your messages are not stored.

<b>Why</b>
To show bus arrivals and your favourites, to understand how the bot is used, and to make your yearly recap.

<b>Where and for how long</b>
On a server in Singapore, until you delete it. It is not shared with anyone. Server logs also record your user ID, username and the kind of request, and are deleted automatically after a short time.

<b>Your data</b>
Log in with Telegram at https://bus.jiayu.io/ to download everything stored about you, or to delete it.

<b>Contact</b>
For questions or requests, email yijiayu@gmail.com or message @jiayu. You will get a reply within 30 days.`
	stringLocationNearby    = "Here are some bus stops near your location:"
	stringNoLocationsNearby = "Oops, I couldn't find any bus stops within 1 km of your location."
)

var (
	stringsTips = []string{
		`🎉 Bus Eta Bot recently rolled out a new onboarding experience! Long-time users can send the /start command again to check it out!`,
		`💡 Favourites have been given a makeover! You can now save favourites with custom names. Use the /favourites command now to try it out!`,
	}
)
