package api

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"

	"main/database"
)

// maxNameLen caps a contact's name (in characters).
const maxNameLen = 80

func (a *API) allContacts() ([]database.Contact, error) {
	list := []database.Contact{}
	err := a.db.Order("name COLLATE NOCASE, number").Find(&list).Error
	return list, err
}

// contactsChanged sends every app the whole list: it's small.
func (a *API) contactsChanged() {
	list, err := a.allContacts()
	if err != nil {
		a.log.Error("load contacts", "error", err)
		return
	}
	a.hub.send(gin.H{"type": "contacts", "contacts": list})
}

func (a *API) listContacts(c *gin.Context) {
	list, err := a.allContacts()
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"contacts": list})
}

// setContact names a number ({"name":"Mom"}); an empty name forgets it.
func (a *API) setContact(c *gin.Context) {
	peer, ok := peerParam(c)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		abort(c, http.StatusBadRequest, "bad request")
		return
	}
	name := strings.Join(strings.Fields(body.Name), " ")
	if utf8.RuneCountInString(name) > maxNameLen {
		abort(c, http.StatusBadRequest, "that name is too long")
		return
	}
	var err error
	if name == "" {
		err = a.db.Delete(&database.Contact{}, "number = ?", peer).Error
	} else {
		err = a.db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "number"}},
			DoUpdates: clause.AssignmentColumns([]string{"name", "updated_at"}),
		}).Create(&database.Contact{Number: peer, Name: name, UpdatedAt: a.now()}).Error
	}
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	a.contactsChanged()
	c.JSON(http.StatusOK, gin.H{"number": peer, "name": name})
}
